// Package testutil isolates tests from real accounts, profiles and networks.
package testutil

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Home(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("AppData", filepath.Join(home, "appdata"))
	t.Setenv("LocalAppData", filepath.Join(home, "local"))
	for _, key := range []string{"CONFIG", "JSON", "WAIT", "TRANSPORT", "CLIENT_ID", "CONNECT_CLIENT_TOKEN", "AUTH_MODE", "SP_DC", "COOKIE_FILE", "THEME", "IMAGE_PROTOCOL"} {
		t.Setenv("SPOTPLAY_"+key, "")
	}
	for _, resolve := range []func() (string, error){os.UserConfigDir, os.UserCacheDir} {
		const msg = "test configuration and cache must be under the temporary home"
		dir, err := resolve()
		require.NoError(t, err, msg)
		require.True(t, strings.HasPrefix(dir, home+string(os.PathSeparator)), msg)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func NoHTTP(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		assert.Fail(t, "offline command attempted an HTTP request")
		return nil, errors.New("network disabled")
	})
}
