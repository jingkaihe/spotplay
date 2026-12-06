package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInspect(t *testing.T) {
	spdcTestHome(t)
	// Login cookies in the environment are read only by 'spotplay auth'.
	t.Setenv("SPOTPLAY_SP_DC", "canary-cookie")
	require.Equal(t, LocalStatus{Source: "not configured"}, Inspect())
	expires := time.Now().UTC().Add(time.Hour)
	cred := spdcCredential{SPDC: "canary-saved", AccessToken: "canary-access", ExpiresAt: expires}
	require.NoError(t, spdcStore(cred))
	got := Inspect()
	require.Equal(t, "sp_dc", got.Source)
	require.True(t, got.Configured)
	require.Empty(t, got.Issue)
	require.NotNil(t, got.CachedExpiry, "status did not use the saved expiry")
	// A zero delta requires the same instant, like time.Time.Equal.
	require.WithinDuration(t, expires, *got.CachedExpiry, 0)
}

func writeStatusFile(t *testing.T, path, data string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
}

func TestInspectInvalidCredential(t *testing.T) {
	path := spdcTestHome(t)
	want := LocalStatus{Source: "sp_dc", Issue: "Saved sp_dc credential is unreadable or invalid."}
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
	path := spdcTestHome(t)
	writeStatusFile(t, path, `{
		"sp_dc":"canary-cookie", "access_token":"canary-access",
		"expires_at":"2030-01-01T00:00:00Z"
	}`)
	require.NoError(t, os.Chmod(path, 0644))
	want := LocalStatus{Source: "sp_dc", Issue: "Saved sp_dc credential is unreadable or invalid."}
	require.Equal(t, want, Inspect(), "non-private credential file")
}
