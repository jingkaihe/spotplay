package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func authStatusTestHome(t *testing.T) {
	t.Helper()
	privateTestHome(t) // isolates and checks both OS credential directories
	forbidLoginIO(t)
}

func authStatusOutput(t *testing.T, jsonMode bool) string {
	t.Helper()
	var out strings.Builder
	if err := authStatus(&out, jsonMode); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, private := range []string{"canary-", "browser-", os.Getenv("HOME"), os.Getenv("SPOTPLAY_BROWSER")} {
		if strings.Contains(text, private) {
			t.Fatal("status disclosed private fixture data")
		}
	}
	return text
}

type statusExpectation struct {
	source, browser, expiry string
	configured, hasIssue    bool
}

func checkAuthStatus(t *testing.T, want statusExpectation) {
	t.Helper()
	var report struct {
		localAuthStatus
		Validation string             `json:"server_validation"`
		Cooldown   authCooldownStatus `json:"api_cooldown"`
	}
	if err := json.Unmarshal([]byte(authStatusOutput(t, true)), &report); err != nil {
		t.Fatal(err)
	}
	got := statusExpectation{
		source:     report.Source,
		browser:    report.Browser,
		configured: report.Configured,
		hasIssue:   report.Issue != "",
	}
	if report.CachedExpiry != nil {
		got.expiry = report.CachedExpiry.Format(time.RFC3339Nano)
	}
	if got != want {
		t.Fatalf("JSON credential status: got %+v, want %+v", got, want)
	}
	if report.Validation != "not checked" || report.Cooldown.State != "none" {
		t.Fatalf("unexpected validation %q or cooldown %q", report.Validation, report.Cooldown.State)
	}

	source := want.source
	if want.browser != "" {
		source += " (" + want.browser + ")"
	}
	state := "not configured"
	if want.configured {
		state = "configured"
	}
	expiry := want.expiry
	if expiry == "" {
		expiry = "unknown"
	}
	text := authStatusOutput(t, false)
	for _, line := range []string{
		"Credential source: " + source,
		"Local credentials: " + state,
		"Cached token expiry: " + expiry,
		"Spotify server validation: not checked",
		"Spotify API cooldown: none",
		report.Issue,
	} {
		if !strings.Contains(text, line) {
			t.Errorf("human status missing %q", line)
		}
	}
}

func TestAuthStatusSourcePrecedence(t *testing.T) {
	authStatusTestHome(t)
	t.Setenv("SPOTPLAY_CLIENT_ID", "canary-client") // not itself a saved credential
	checkAuthStatus(t, statusExpectation{source: "not configured"})
	profileTestMissing(t, profileTestDir(t))
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	profileTestMissing(t, filepath.Dir(cache))

	// Expired on purpose: status must not refresh, even for a legacy OAuth
	// credential stored without a mode preference.
	expires := time.Unix(1600000000, 0).UTC()
	credential := oauthCredential{
		ClientID:     "canary-client",
		AccessToken:  "canary-access",
		RefreshToken: "canary-refresh",
		ExpiresAt:    expires,
	}
	if err := oauthStore(credential); err != nil {
		t.Fatal(err)
	}
	oauthStatus := statusExpectation{source: "OAuth", configured: true, expiry: expires.Format(time.RFC3339Nano)}
	checkAuthStatus(t, oauthStatus)
	root, err := profileRoot(false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := profileWrite(root, profilePreference{Mode: "oauth"}); err != nil {
		t.Fatal(err)
	}
	checkAuthStatus(t, oauthStatus)

	session := profileTestSession("canary-web-token")
	session.Expiry = expires.Add(time.Hour).UnixMilli()
	webExpiry := time.UnixMilli(session.Expiry).UTC().Format(time.RFC3339Nano)
	// Legacy Chromium profiles can be identified but cannot authenticate,
	// even if the cache has a signed-in token for the matching generation.
	browsers := []struct {
		want         statusExpectation
		cachedExpiry string
	}{
		{statusExpectation{source: "browser", browser: "chromium", hasIssue: true}, ""},
		{statusExpectation{source: "browser", browser: "chrome", configured: true}, webExpiry},
	}
	for _, tc := range browsers {
		pref := profileTestPreference(t, tc.want.browser)
		checkAuthStatus(t, tc.want) // No cached token for this generation yet.
		if err := storeCookieToken(cache, cookieCache{Key: pref.key(), Session: session}); err != nil {
			t.Fatal(err)
		}
		tc.want.expiry = tc.cachedExpiry
		checkAuthStatus(t, tc.want)
	}

	const cookie = "canary-cookie"
	file := filepath.Join(t.TempDir(), "canary-username")
	profileTestFile(t, file, []byte(cookie+"\n"))
	t.Setenv("SPOTPLAY_COOKIE_FILE", file)
	fileStatus := statusExpectation{source: "SPOTPLAY_COOKIE_FILE", configured: true}
	checkAuthStatus(t, fileStatus)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(cookie)))
	if err := storeCookieToken(cache, cookieCache{Key: key, Session: session}); err != nil {
		t.Fatal(err)
	}
	fileStatus.expiry = webExpiry
	checkAuthStatus(t, fileStatus)

	cases := []struct {
		token, cookie, file string
		want                statusExpectation
	}{
		{"", cookie, file, statusExpectation{source: "conflicting overrides", hasIssue: true}},
		{"canary-override", cookie, file, statusExpectation{source: "SPOTPLAY_ACCESS_TOKEN", configured: true}},
		{"", cookie, "", statusExpectation{source: "SPOTPLAY_SP_DC", configured: true, expiry: webExpiry}},
		{"", "canary-other-account", "", statusExpectation{source: "SPOTPLAY_SP_DC", configured: true}},
	}
	for _, tc := range cases {
		t.Setenv("SPOTPLAY_ACCESS_TOKEN", tc.token)
		t.Setenv("SPOTPLAY_SP_DC", tc.cookie)
		t.Setenv("SPOTPLAY_COOKIE_FILE", tc.file)
		checkAuthStatus(t, tc.want)
	}
}

func TestAuthStatusInvalidSources(t *testing.T) {
	authStatusTestHome(t)
	root, err := profileRoot(true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := profileWrite(root, profilePreference{Mode: "oauth"}); err != nil {
		t.Fatal(err)
	}
	invalidOAuth := statusExpectation{source: "OAuth", hasIssue: true}
	checkAuthStatus(t, invalidOAuth)
	profileTestFile(t, filepath.Join(root.Name(), "oauth.json"), []byte("canary-broken"))
	checkAuthStatus(t, invalidOAuth)

	missingGeneration := "browser-" + strings.Repeat("a", 32)
	for _, browser := range []string{"chrome", "chromium"} {
		missingProfile := profilePreference{Mode: "cookies", Browser: browser, Generation: missingGeneration}
		if err := profileWrite(root, missingProfile); err != nil {
			t.Fatal(err)
		}
		checkAuthStatus(t, statusExpectation{source: "browser", browser: browser, hasIssue: true})
	}
	settings := filepath.Join(root.Name(), profileSettings)
	profileTestFile(t, settings, []byte(`{"mode":"cookies","browser":"canary-untrusted"}`))
	checkAuthStatus(t, statusExpectation{source: "unknown", hasIssue: true})

	t.Setenv("SPOTPLAY_SP_DC", "sp_dc=canary-cookie")
	checkAuthStatus(t, statusExpectation{source: "SPOTPLAY_SP_DC", hasIssue: true})
	t.Setenv("SPOTPLAY_SP_DC", "")
	file := filepath.Join(t.TempDir(), "canary-missing")
	t.Setenv("SPOTPLAY_COOKIE_FILE", file)
	invalidFile := statusExpectation{source: "SPOTPLAY_COOKIE_FILE", hasIssue: true}
	checkAuthStatus(t, invalidFile)
	profileTestFile(t, file, []byte(" \n"))
	checkAuthStatus(t, invalidFile)
	if runtime.GOOS != "windows" {
		profileTestFile(t, file, []byte("canary-cookie"))
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		checkAuthStatus(t, invalidFile)
	}
}

func TestAuthStatusInvalidSessionCache(t *testing.T) {
	authStatusTestHome(t)
	const cookie = "canary-cookie"
	t.Setenv("SPOTPLAY_SP_DC", cookie)
	cache, err := cookieCachePath()
	if err != nil {
		t.Fatal(err)
	}
	session := profileTestSession("canary-token")
	*session.Anonymous = true
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(cookie)))
	if err := storeCookieToken(cache, cookieCache{Key: key, Session: session}); err != nil {
		t.Fatal(err)
	}
	invalidCache := statusExpectation{source: "SPOTPLAY_SP_DC", configured: true, hasIssue: true}
	checkAuthStatus(t, invalidCache)
	profileTestFile(t, cache, []byte("canary-bad-json"))
	checkAuthStatus(t, invalidCache)
}

func TestAuthStatusCooldown(t *testing.T) {
	authStatusTestHome(t)
	now := time.Unix(1600000000, 0).UTC()
	deadline := now.Add(2*time.Second + time.Millisecond)
	cooldown := describeAuthCooldown(now, deadline, nil)
	wantText := []string{
		"active",
		deadline.Format(time.RFC3339Nano),
		"Wait the full delay",
		"persists",
		"spotplay help auth",
	}
	for _, jsonMode := range []bool{false, true} {
		var b strings.Builder
		if err := writeAuthStatus(&b, jsonMode, inspectLocalAuth(), cooldown); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		for _, want := range wantText {
			if !strings.Contains(out, want) {
				t.Errorf("cooldown missing %q (JSON: %t)", want, jsonMode)
			}
		}
		if jsonMode {
			var report struct {
				Cooldown authCooldownStatus `json:"api_cooldown"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			got := report.Cooldown
			if got.Until == nil || !got.Until.Equal(deadline) || got.RetryAfterSeconds != 3 {
				t.Fatalf("unexpected structured cooldown: %+v", got)
			}
		} else if !strings.Contains(out, "3 seconds remaining") {
			t.Fatal("rounded the cooldown down")
		}
	}
	got := describeAuthCooldown(now, deadline, errors.New("canary-private-path"))
	if got.State != "unknown" || strings.Contains(got.Advice, "canary-") {
		t.Fatal("did not safely report unreadable cooldown")
	}
}
