package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func privateTestHome(t *testing.T) {
	t.Helper()
	oauthTestHome(t)
	home := os.Getenv("HOME")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "local"))
	p, err := cookieCachePath()
	if err != nil || !strings.HasPrefix(p, home+string(os.PathSeparator)) {
		t.Fatal("test cache not isolated")
	}
	for _, k := range []string{"SPOTPLAY_ACCESS_TOKEN", "SPOTPLAY_SP_DC", "SPOTPLAY_COOKIE_FILE"} {
		t.Setenv(k, "")
	}
}
func TestWebSessionPolicy(t *testing.T) {
	now := time.Now()
	yes, no := true, false
	for _, s := range []webSession{{"abc", now.Add(time.Hour).UnixMilli(), nil}, {"abc", now.Add(time.Hour).UnixMilli(), &yes}, {"", now.Add(time.Hour).UnixMilli(), &no}, {"abc", now.UnixMilli(), &no}} {
		if s.usable(now) {
			t.Fatal("accepted an unusable session")
		}
	}
	for u, want := range map[string]bool{"https://open.spotify.com/api/token?version=1": true, "https://open.spotify.com/get_access_token": true, "https://open.spotify.com.other.example/api/token": false, "http://open.spotify.com/api/token": false, "https://open.spotify.com/fake": false, "https://open.spotify.com@other.example/api/token": false} {
		if tokenResponse(u) != want {
			t.Errorf("tokenResponse(%s) != %v", u, want)
		}
	}
}
func TestCookieCacheAndLogout(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	calls := 0
	logins := authLogins{
		cookie: func(_ context.Context, cookie string) (webSession, error) {
			calls++
			if cookie != "session-A" && cookie != "session-B" {
				t.Fatal("unexpected cookie passed to temporary Chrome login")
			}
			return profileTestSession("derived"), nil
		},
	}
	var out bytes.Buffer
	login := func() {
		t.Helper()
		if err := authRunWith(ctx, []string{"--interactive"}, &out, logins); err != nil {
			t.Fatal(err)
		}
		if err := authRunWith(ctx, nil, &out, authLogins{}); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SPOTPLAY_SP_DC", "session-A")
	login()
	file := filepath.Join(t.TempDir(), "cookie")
	profileTestFile(t, file, []byte("session-B\n"))
	t.Setenv("SPOTPLAY_SP_DC", "")
	t.Setenv("SPOTPLAY_COOKIE_FILE", file)
	login()
	login() // No second mint for the same cookie.
	if calls != 2 {
		t.Fatalf("mint count: %d", calls)
	}
	profileTestMissing(t, profileTestDir(t))
	p, _ := cookieCachePath()
	b, err := readPrivate(p, 32000)
	if err != nil || bytes.Contains(b, []byte("session-B")) {
		t.Fatalf("raw cookie in cache or unsafe cache: %v", err)
	}
	if strings.Contains(out.String(), "session-") || strings.Contains(out.String(), "derived") {
		t.Fatal("credential leaked in output")
	}
	got, err := accessToken(ctx)
	if got != "derived" || err != nil {
		t.Fatalf("cached env cookie: %v", err)
	}
	if err := run(ctx, []string{"auth", "logout"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cached token remains")
	}
}

func forbidLoginIO(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = oauthTestTransport(func(*http.Request) (*http.Response, error) {
		t.Error("offline session selection made an HTTP request")
		return nil, errors.New("network disabled")
	})
	exe := filepath.Join(t.TempDir(), "chrome")
	t.Setenv("SPOTPLAY_BROWSER", exe)
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(exe, []byte("#!/bin/sh\n: > \"$0.started\"\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { profileTestMissing(t, exe+".started") })
	}
}

func expectCredentialUnchanged(t *testing.T, path string) {
	t.Helper()
	before, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Cleanup(func() { profileTestMissing(t, path) })
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Errorf("offline selection changed %s", filepath.Base(path))
		}
	})
}

func checkOfflineCookieMiss(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{
		{"auth"},
		{"auth", "--mode", "cookies", "--browser", "chrome"},
		{"search", "fixture"},
	} {
		err := run(context.Background(), args, io.Discard)
		if !errors.Is(err, errNoCachedSession) {
			t.Fatalf("%v: expected an offline cache miss, got %v", args, err)
		}
	}
}

func TestOfflineCookieSelection(t *testing.T) {
	privateTestHome(t)
	forbidLoginIO(t)
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	checkOfflineCookieMiss(t)
	profileTestMissing(t, profileTestDir(t))
	profileTestMissing(t, filepath.Dir(cache))

	p := profileTestPreference(t, "chrome")
	if err := oauthStore(oauthCredential{
		ClientID:     "fixture-client",
		AccessToken:  "fixture-oauth",
		RefreshToken: "fixture-refresh",
		ExpiresAt:    time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	dir := profileTestDir(t)
	expectCredentialUnchanged(t, filepath.Join(dir, profileSettings))
	expectCredentialUnchanged(t, filepath.Join(dir, "oauth.json"))
	expectCredentialUnchanged(t, filepath.Join(dir, p.Generation, profileMarker))

	const raw = "fixture-cookie"
	t.Run("profile", func(t *testing.T) {
		checkCookieCacheStates(t, cache, p.key(), cookieKey(raw))
	})
	t.Run("env", func(t *testing.T) {
		t.Setenv("SPOTPLAY_SP_DC", raw)
		checkCookieCacheStates(t, cache, cookieKey(raw), p.key())
	})
	t.Run("file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "cookie")
		profileTestFile(t, file, []byte(raw+"\n"))
		t.Setenv("SPOTPLAY_COOKIE_FILE", file)
		expectCredentialUnchanged(t, file)
		checkCookieCacheStates(t, cache, cookieKey(raw), p.key())
	})
}

func checkCookieCacheStates(t *testing.T, cache, key, otherKey string) {
	t.Helper()
	for _, state := range []string{"empty", "expired", "mismatched", "usable"} {
		t.Run(state, func(t *testing.T) {
			c := cookieCache{Key: key, Session: profileTestSession("fixture-token")}
			switch state {
			case "expired":
				c.Session.Expiry = time.Now().Add(-time.Minute).UnixMilli()
			case "mismatched":
				c.Key = otherKey
			}
			if state == "empty" {
				if err := forgetCookieToken(); err != nil {
					t.Fatal(err)
				}
			} else if err := storeCookieToken(cache, c); err != nil {
				t.Fatal(err)
			}
			expectCredentialUnchanged(t, cache)
			if state != "usable" {
				checkOfflineCookieMiss(t)
				return
			}
			var out bytes.Buffer
			if err := run(context.Background(), []string{"auth"}, &out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "cached") || strings.Contains(out.String(), "fixture-") {
				t.Fatal("missing or unsafe cached-session confirmation")
			}
			token, err := accessToken(context.Background())
			if err != nil || token != c.Session.Token {
				t.Fatal("did not reuse the selected cookie token")
			}
		})
	}
}

func TestAuthInput(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	var out bytes.Buffer
	if err := run(ctx, []string{"search", "help"}, &out); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("search term routed incorrectly: %v", err)
	}
	if err := run(ctx, []string{"help", "auth"}, &out); err != nil || !strings.Contains(out.String(), oauthRedirectURI) {
		t.Fatalf("help: %v", err)
	}
	for _, c := range []string{"", "sp_dc=secret", "x; y=z", "a\nb", "a b", strings.Repeat("a", 4097)} {
		if validCookieValue(c) {
			t.Error("accepted malformed cookie")
		}
	}
	file := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPOTPLAY_COOKIE_FILE", file)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := accessToken(ctx); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatal("public cookie file accepted")
		}
	}
	t.Setenv("SPOTPLAY_SP_DC", "secret")
	if _, err := accessToken(ctx); err == nil {
		t.Fatal("ambiguous cookie settings accepted")
	}
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "provided")
	if got, err := accessToken(ctx); got != "provided" || err != nil {
		t.Fatal("explicit access token did not take precedence")
	}
}
func TestSpotifyURIValidation(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	for _, arg := range []string{id, "spotify:track:" + id, "https://open.spotify.com/intl-de/track/" + id + "?si=share"} {
		got, err := spotifyURI(arg, "track", "track")
		if err != nil || got != "spotify:track:"+id {
			t.Fatalf("%s: %v", arg, err)
		}
	}
	for _, arg := range []string{"https://open.spotify.com.other.test/track/" + id, "http://open.spotify.com/track/" + id, "spotify:track:short", "spotify:album:" + id, "https://user@open.spotify.com/track/" + id} {
		if _, e := spotifyURI(arg, "track", "track"); e == nil {
			t.Errorf("accepted %s", arg)
		}
	}
	if got, err := spotifyURI("spotify:user:spotify", "", "user"); err != nil || got != "spotify:user:spotify" {
		t.Fatal("legacy user ID rejected")
	}
}
