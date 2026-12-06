// Package testutil isolates tests from real accounts, profiles and networks.
package testutil

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	for _, key := range []string{"CONFIG", "JSON", "WAIT", "TRANSPORT", "CLIENT_ID", "CONNECT_CLIENT_TOKEN", "AUTH_MODE", "SP_DC", "COOKIE_FILE"} {
		t.Setenv("SPOTPLAY_"+key, "")
	}
	for _, resolve := range []func() (string, error){os.UserConfigDir, os.UserCacheDir} {
		dir, err := resolve()
		if err != nil || !strings.HasPrefix(dir, home+string(os.PathSeparator)) {
			t.Fatal("test configuration and cache must be under the temporary home")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func NoHTTP(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("offline command attempted an HTTP request")
		return nil, errors.New("network disabled")
	})
}
