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
	forbidLoginIO(t)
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
		{"--browser=chrome", "--mode=oauth"},
		{"--interactive", "--mode=oauth"},
		{"--other"},
		{"login", "--browser=chrome"},
		{"logout", "extra"},
		{"--mode=cookies", "login"},
		{"unexpected"},
	} {
		if err := authRunWith(ctx, args, io.Discard, authLogins{}); err == nil {
			t.Errorf("accepted args %q", args)
		}
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"logout"}} {
		if err := authRunWith(ctx, args, &out, authLogins{}); err != nil {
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

func TestProfileModeLifecycle(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	dir := profileTestDir(t)
	settings := filepath.Join(dir, profileSettings)
	var out bytes.Buffer
	var browserUsed, profileUsed, returnToken string
	var browserErr error
	signIn := func(_ context.Context, browser, path string, _ io.Writer) (webSession, error) {
		if filepath.Dir(path) != dir || !profileGeneration.MatchString(filepath.Base(path)) {
			t.Fatal("unexpected profile location")
		}
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 1 || entries[0].Name() != profileMarker {
			t.Fatal("sign-in profile was not fresh")
		}
		profileTestFile(t, filepath.Join(path, "browser-data"), []byte("fixture"))
		browserUsed, profileUsed = browser, path
		return profileTestSession(returnToken), browserErr
	}
	oauthFailure := false
	oauthCalls := 0
	login := func(context.Context, io.Writer) error {
		oauthCalls++
		if oauthFailure {
			return errors.New("fixture login failed")
		}
		return oauthStore(oauthCredential{ClientID: "fixture", AccessToken: "fixture-access", RefreshToken: "fixture-refresh", ExpiresAt: time.Now().Add(time.Hour)})
	}
	run := func(args ...string) error {
		return authRunWith(ctx, args, &out, authLogins{profile: signIn, oauth: login})
	}
	checkToken := func(want string) {
		t.Helper()
		tok, configured, err := profileCookieToken(ctx)
		if err != nil || !configured || tok != want {
			t.Fatalf("unexpected cached result (configured %t, err %v)", configured, err)
		}
	}
	returnToken = "fixture-first"
	if err := run("--interactive"); err != nil {
		t.Fatal(err)
	}
	if browserUsed != "chrome" || oauthCalls != 0 {
		t.Fatal("interactive login did not select Chrome cookies")
	}
	first := profileUsed
	checkToken(returnToken)
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "explicit-fixture")
	if tok, err := accessToken(ctx); err != nil || tok != "explicit-fixture" {
		t.Fatal("explicit environment credential did not override the saved profile")
	}
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "")
	for _, p := range []string{dir, first, settings} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !profilePrivate(st) {
			t.Fatal("public profile or settings")
		}
	}
	before, err := os.Stat(settings)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(settings)
	if err != nil || bytes.Contains(b, []byte(returnToken)) {
		t.Fatal("could not read token-free preference")
	}
	// Interrupted sign-in, anonymous/invalid session and OAuth denial leave the
	// previous generation and cached account usable.
	browserErr = context.Canceled
	if err := run("--interactive"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation not propagated")
	}
	profileTestMissing(t, profileUsed)
	browserErr = nil
	returnToken = ""
	if err := run("--interactive"); err == nil {
		t.Fatal("accepted invalid session")
	}
	profileTestMissing(t, profileUsed)
	oauthFailure = true
	if err := run("--mode=oauth"); err == nil {
		t.Fatal("OAuth login error discarded")
	}
	oauthFailure = false
	checkToken("fixture-first")
	returnToken = "fixture-second"
	if err := run("--mode", "cookies", "--browser", "chrome", "--interactive"); err != nil {
		t.Fatal(err)
	}
	second := profileUsed
	if first == second || browserUsed != "chrome" {
		t.Fatal("relogin did not switch to a fresh Chrome profile")
	}
	profileTestMissing(t, first)
	checkToken(returnToken)
	after, err := os.Stat(settings)
	if err != nil || os.SameFile(before, after) {
		t.Fatal("preference not atomically replaced")
	}
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := run("login"); err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, second)
	profileTestMissing(t, cache)
	if tok, ok, err := profileCookieToken(ctx); tok != "" || ok || err != nil {
		t.Fatal("login alias did not select OAuth")
	}
	if _, err := oauthLoad(); err != nil {
		t.Fatal(err)
	}
	if err := run("--mode=oauth"); err != nil || oauthCalls != 3 {
		t.Fatalf("explicit OAuth selection: %v", err)
	}
	if err := run("--browser=chrome", "--interactive"); err != nil {
		t.Fatal(err)
	}
	checkToken(returnToken)
	sibling := filepath.Join(dir, "unrelated.json")
	profileTestFile(t, sibling, []byte("keep"))
	for range 2 {
		if err := run("logout"); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{profileUsed, settings, cache, filepath.Join(dir, "oauth.json")} {
		profileTestMissing(t, p)
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatal("logout removed unrelated config")
	}
	if strings.Contains(out.String(), "fixture-") {
		t.Fatal("credential leaked in output")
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

func TestProfileFailedPreferenceCommit(t *testing.T) {
	privateTestHome(t)
	dir := profileTestDir(t)
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	previous := cookieCache{Key: "previous-key", Session: profileTestSession("fixture-previous")}
	if err := storeCookieToken(cache, previous); err != nil {
		t.Fatal(err)
	}
	var created string
	signIn := func(_ context.Context, _ string, path string, _ io.Writer) (webSession, error) {
		created = path
		// A failed settings commit must not displace the previously cached token.
		if err := os.Mkdir(filepath.Join(dir, profileSettings), 0700); err != nil {
			t.Fatal(err)
		}
		return profileTestSession("fixture"), nil
	}
	ctx := context.Background()
	err = authRunWith(ctx, []string{"--interactive"}, io.Discard, authLogins{profile: signIn})
	if err == nil || created == "" {
		t.Fatal("expected settings commit failure")
	}
	profileTestMissing(t, created)
	if token, err := cachedSession(ctx, previous.Key); err != nil || token != previous.Session.Token {
		t.Fatal("failed sign-in displaced the previous session")
	}
	if err := profileLogout(io.Discard); err == nil {
		t.Fatal("logout accepted settings directory")
	}
	if st, err := os.Stat(filepath.Join(dir, profileSettings)); err != nil || !st.IsDir() {
		t.Fatal("removed directory instead of settings file")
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
	if err := authRunWith(context.Background(), nil, io.Discard, authLogins{}); err == nil {
		t.Fatal("followed symlink to sign in")
	}
	if err := profileLogout(io.Discard); err == nil {
		t.Fatal("followed symlink during logout")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 3 {
		t.Fatal("modified symlink target")
	}
}
