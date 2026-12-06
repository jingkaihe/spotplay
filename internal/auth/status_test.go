package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"spotplay/internal/testutil"
)

func TestInspectIgnoresLegacySources(t *testing.T) {
	const generation = "browser-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const browserPreference = `{"mode":"cookies","browser":"chrome","generation":"` + generation + `"}`
	const legacyCache = `{
		"Key": "profile:chrome:` + generation + `",
		"Session": {"accessToken":"canary-session", "accessTokenExpirationTimestampMs":4102444800000, "isAnonymous":false}
	}`
	cookieFile := filepath.Join(t.TempDir(), "canary-cookie-file")
	if err := os.WriteFile(cookieFile, []byte("canary-cookie"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, token, cookie, file, preference string
	}{
		{name: "access token", token: "canary-override"},
		{name: "cookie", cookie: "canary-cookie"},
		{name: "cookie file", file: cookieFile},
		{name: "conflicting cookies", cookie: "canary-cookie", file: cookieFile},
		{name: "OAuth preference", preference: `{"mode":"oauth"}`},
		{name: "browser preference", preference: browserPreference},
		{name: "malformed preference", preference: "canary-broken-settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.Home(t)
			t.Setenv("SPOTPLAY_ACCESS_TOKEN", tc.token)
			t.Setenv("SPOTPLAY_SP_DC", tc.cookie)
			t.Setenv("SPOTPLAY_COOKIE_FILE", tc.file)
			t.Setenv("SPOTPLAY_CLIENT_ID", "canary-other-client")
			config, err := os.UserConfigDir()
			if err != nil {
				t.Fatal(err)
			}
			if tc.preference != "" {
				writeStatusFile(t, filepath.Join(config, "spotplay", "auth.json"), tc.preference)
			}
			cache, err := os.UserCacheDir()
			if err != nil {
				t.Fatal(err)
			}
			writeStatusFile(t, filepath.Join(cache, "spotplay", "session.json"), legacyCache)
			if got := Inspect(); got != (LocalStatus{Source: "not configured"}) {
				t.Fatal("legacy settings supplied or masked a missing credential")
			}
			expires := time.Now().UTC().Add(time.Hour)
			cred := oauthCredential{
				ClientID:     "canary-client",
				AccessToken:  "canary-access",
				RefreshToken: "canary-refresh",
				ExpiresAt:    expires,
			}
			if err := oauthStore(cred); err != nil {
				t.Fatal(err)
			}
			got := Inspect()
			if got.Source != "OAuth" || !got.Configured || got.Issue != "" {
				t.Fatal("legacy settings masked the saved OAuth credential")
			}
			if got.CachedExpiry == nil || !got.CachedExpiry.Equal(expires) {
				t.Fatal("status did not use the saved OAuth expiry")
			}
		})
	}
}

func writeStatusFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestInspectInvalidCredential(t *testing.T) {
	path := oauthTestHome(t)
	want := LocalStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	for _, contents := range []string{"canary-broken-json", `{"access_token":"canary-incomplete"}`} {
		writeStatusFile(t, path, contents)
		if Inspect() != want {
			t.Fatal("did not safely report a malformed credential")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if Inspect() != want {
		t.Fatal("did not safely report a non-regular credential file")
	}
}

func TestInspectNonPrivateCredential(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file permissions")
	}
	path := oauthTestHome(t)
	writeStatusFile(t, path, `{
		"client_id":"canary-client", "access_token":"canary-access",
		"refresh_token":"canary-refresh", "expires_at":"2030-01-01T00:00:00Z"
	}`)
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	want := LocalStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	if Inspect() != want {
		t.Fatal("did not safely report a non-private credential file")
	}
}
