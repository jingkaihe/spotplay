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
	later := now.Add(time.Hour).UnixMilli()
	yes, no := true, false
	for _, s := range []webSession{
		{Token: "abc", Expiry: later},
		{Token: "abc", Expiry: later, Anonymous: &yes},
		{Expiry: later, Anonymous: &no},
		{Token: "abc", Expiry: now.UnixMilli(), Anonymous: &no},
	} {
		if s.usable(now) {
			t.Fatal("accepted an unusable session")
		}
	}
}

func TestLogoutRemovesLegacyCookieCache(t *testing.T) {
	privateTestHome(t)
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	previous := cookieCache{Key: "legacy", Session: profileTestSession("test-token")}
	if err := storeCookieToken(cache, previous); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"auth", "logout"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, cache)
}

func forbidLoginHTTP(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = oauthTestTransport(func(*http.Request) (*http.Response, error) {
		t.Error("offline session selection made an HTTP request")
		return nil, errors.New("network disabled")
	})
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
	forbidLoginHTTP(t)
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
