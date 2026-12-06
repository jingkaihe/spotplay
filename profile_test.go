package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func profileNew(r *os.Root) (string, error) {
	name := "browser-" + profileID()
	if err := r.Mkdir(name, 0700); err != nil {
		return "", err
	}
	if err := r.WriteFile(filepath.Join(name, profileMarker), []byte(name), 0600); err != nil {
		return "", errors.Join(err, r.RemoveAll(name))
	}
	return name, nil
}

// Write an old-format fixture. Production code can read these but no longer creates them.
func storeCookieToken(path string, cached cookieCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(cached)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func profileTestSession(token string) webSession {
	anonymous := false
	return webSession{Token: token, Anonymous: &anonymous, Expiry: time.Now().Add(time.Hour).UnixMilli()}
}

func profileTestDir(t *testing.T) string {
	t.Helper()
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(base, "spotplay")
}

func profileTestMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: expected not to exist, got %v", filepath.Base(path), err)
	}
}

func profileTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func profileTestPreference(t *testing.T, browser string) profilePreference {
	t.Helper()
	r, err := profileRoot(true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	name, err := profileNew(r)
	if err != nil {
		t.Fatal(err)
	}
	p := profilePreference{Mode: "cookies", Browser: browser, Generation: name}
	if err := profileWrite(r, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLegacyChromiumLogout(t *testing.T) {
	privateTestHome(t)
	forbidLoginHTTP(t)
	p := profileTestPreference(t, "chromium")
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := storeCookieToken(cache, cookieCache{Key: p.key(), Session: profileTestSession("fixture")}); err != nil {
		t.Fatal(err)
	}
	checkOfflineCookieMiss(t)
	if err := profileLogout(io.Discard); err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, filepath.Join(profileTestDir(t), p.Generation))
	profileTestMissing(t, cache)
}

func TestProfileDispatch(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	for _, args := range [][]string{
		{"--mode"},
		{"--mode=unknown"},
		{"--browser=safari"},
		{"--browser=chromium"},
		{"--interactive", "--browser=chromium"},
		{"--profile=../invalid", "--mode=oauth"},
		{"--mode=cookies", "--profile=Default"},
		{"--interactive"},
		{"--interactive", "--mode=oauth"},
		{"--other"},
		{"login", "--browser=chrome"},
		{"logout", "extra"},
		{"--mode=cookies", "login"},
		{"unexpected"},
	} {
		if err := authRun(ctx, args, io.Discard); err == nil {
			t.Errorf("accepted args %q", args)
		}
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"logout"}} {
		if err := authRun(ctx, args, &out); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), "Signed out locally") {
		t.Fatal("no logout confirmation")
	}
	if _, ok, err := profileCookieToken(ctx); ok || err != nil {
		t.Fatalf("empty config: %t %v", ok, err)
	}
	profileTestMissing(t, profileTestDir(t))
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, filepath.Dir(cache))
}

func TestOAuthReplacesLegacySessionOnlyAfterSuccess(t *testing.T) {
	privateTestHome(t)
	old := profileTestPreference(t, "chrome")
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	session := profileTestSession("legacy-token")
	if err := storeCookieToken(cache, cookieCache{Key: old.key(), Session: session}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	denied := errors.New("authorization denied")
	denyLogin := func(context.Context, io.Writer) error { return denied }
	if err := selectOAuth(ctx, io.Discard, denyLogin); !errors.Is(err, denied) {
		t.Fatalf("failed login: %v", err)
	}
	if got, err := accessToken(ctx); err != nil || got != session.Token {
		t.Fatal("failed login changed the selected account")
	}
	completeLogin := func(context.Context, io.Writer) error {
		return oauthStore(oauthCredential{
			ClientID:     "fixture",
			AccessToken:  "oauth-token",
			RefreshToken: "refresh",
			ExpiresAt:    time.Now().Add(time.Hour),
		})
	}
	if err := selectOAuth(ctx, io.Discard, completeLogin); err != nil {
		t.Fatal(err)
	}
	if got, err := accessToken(ctx); err != nil || got != "oauth-token" {
		t.Fatalf("OAuth session not selected: %v", err)
	}
	profileTestMissing(t, filepath.Join(profileTestDir(t), old.Generation))
	profileTestMissing(t, cache)
}

func TestChromeProfileSelectsOAuth(t *testing.T) {
	privateTestHome(t)
	t.Setenv("SPOTPLAY_CLIENT_ID", "")
	for _, args := range [][]string{
		{"--browser", "chrome", "--profile", "Default"},
		{"--profile", "Profile 1"},
		{"--mode", "oauth", "--browser", "chrome"},
	} {
		err := authRun(context.Background(), args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "SPOTPLAY_CLIENT_ID") {
			t.Errorf("%v: expected OAuth client ID instructions, got %v", args, err)
		}
	}
}

func TestProfileUntrustedPreferences(t *testing.T) {
	privateTestHome(t)
	r, err := profileRoot(true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	dir := r.Name()
	makeDir := func(path string) {
		t.Helper()
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	foreign := "browser-" + strings.Repeat("a", 32)
	makeDir(filepath.Join(dir, foreign))
	file := filepath.Join(dir, foreign, "keep")
	profileTestFile(t, file, []byte("keep"))
	outside := t.TempDir()
	target := filepath.Join(outside, "keep")
	profileTestFile(t, target, []byte("keep"))
	orphan, err := profileNew(r)
	if err != nil {
		t.Fatal(err)
	}
	genLink := "browser-" + strings.Repeat("b", 32)
	markerLink := "browser-" + strings.Repeat("c", 32)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(dir, genLink)); err != nil {
			t.Fatal(err)
		}
		makeDir(filepath.Join(dir, markerLink))
		externalMarker := filepath.Join(outside, "marker")
		profileTestFile(t, externalMarker, []byte(markerLink))
		if err := os.Symlink(externalMarker, filepath.Join(dir, markerLink, profileMarker)); err != nil {
			t.Fatal(err)
		}
		// Links embedded in a legitimate browser profile must not be followed on removal.
		if err := os.Symlink(outside, filepath.Join(dir, orphan, "outside")); err != nil {
			t.Fatal(err)
		}
	}
	for _, gen := range []string{"", outside, "..", "../outside", foreign, genLink, markerLink} {
		p := profilePreference{Mode: "cookies", Browser: "chrome", Generation: gen}
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		profileTestFile(t, filepath.Join(dir, profileSettings), b)
		if _, _, err := profileCookieToken(context.Background()); err == nil {
			t.Error("accepted an unowned or invalid generation")
		}
	}
	// Even corrupt settings cannot redirect cleanup, or hide an owned orphan.
	profileTestFile(t, filepath.Join(dir, profileSettings), []byte("{invalid"))
	if err := profileLogout(io.Discard); err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, filepath.Join(dir, orphan))
	profileTestMissing(t, filepath.Join(dir, profileSettings))
	for _, p := range []string{file, target} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal("removed an unrelated file")
		}
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{genLink, markerLink} {
			if _, err := r.Lstat(name); err != nil {
				t.Fatal("removed unrelated generation lookalike")
			}
		}
	}
}

func TestProfileSymlinkParents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires unprivileged symlinks")
	}
	privateTestHome(t)
	dir := profileTestDir(t)
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for _, p := range []string{dir, filepath.Dir(cache)} {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"oauth.json", profileSettings, filepath.Base(cache)} {
		profileTestFile(t, filepath.Join(outside, file), []byte("keep"))
	}
	if err := authRun(context.Background(), nil, io.Discard); err == nil {
		t.Fatal("followed symlink to sign in")
	}
	if err := profileLogout(io.Discard); err == nil {
		t.Fatal("followed symlink during logout")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 3 {
		t.Fatal("modified symlink target")
	}
}
