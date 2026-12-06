package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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
	require.NoError(t, os.WriteFile(cookieFile, []byte("canary-cookie"), 0600))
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
			require.NoError(t, err)
			if tc.preference != "" {
				writeStatusFile(t, filepath.Join(config, "spotplay", "auth.json"), tc.preference)
			}
			cache, err := os.UserCacheDir()
			require.NoError(t, err)
			writeStatusFile(t, filepath.Join(cache, "spotplay", "session.json"), legacyCache)
			require.Equal(t, LocalStatus{Source: "not configured"}, Inspect(),
				"legacy settings supplied or masked a missing credential")
			expires := time.Now().UTC().Add(time.Hour)
			cred := oauthCredential{
				ClientID:     "canary-client",
				AccessToken:  "canary-access",
				RefreshToken: "canary-refresh",
				ExpiresAt:    expires,
			}
			require.NoError(t, oauthStore(cred))
			got := Inspect()
			require.Equal(t, "OAuth", got.Source, "legacy settings masked the saved OAuth credential")
			require.True(t, got.Configured, "legacy settings masked the saved OAuth credential")
			require.Empty(t, got.Issue)
			require.NotNil(t, got.CachedExpiry, "status did not use the saved OAuth expiry")
			// A zero delta requires the same instant, like time.Time.Equal.
			require.WithinDuration(t, expires, *got.CachedExpiry, 0)
		})
	}
}

func writeStatusFile(t *testing.T, path, data string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
}

func TestInspectInvalidCredential(t *testing.T) {
	path := oauthTestHome(t)
	want := LocalStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	for _, contents := range []string{"canary-broken-json", `{"access_token":"canary-incomplete"}`} {
		writeStatusFile(t, path, contents)
		require.Equal(t, want, Inspect(), "malformed credential %q", contents)
	}
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0700))
	require.Equal(t, want, Inspect(), "non-regular credential file")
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
	require.NoError(t, os.Chmod(path, 0644))
	want := LocalStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	require.Equal(t, want, Inspect(), "non-private credential file")
}
