package spotify

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Seed the on-disk credential independently of auth's implementation.
func seedOAuth(t *testing.T, accessToken string) {
	t.Helper()
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "spotplay")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"client_id":     "test-client",
		"access_token":  accessToken,
		"refresh_token": "test-refresh",
		"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oauth.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestExecutePlayerTransport(t *testing.T) {
	testutil.Home(t)
	const token = "test-stored-oauth"
	seedOAuth(t, token)
	t.Setenv("SPOTPLAY_SP_DC", "retired-cookie")
	t.Setenv("SPOTPLAY_COOKIE_FILE", "")
	r := playerFixtureRequest(t, "devices")
	const webURL = "https://api.spotify.com/v1/me/player/devices"
	const connectURL = "https://spclient.wg.spotify.com/connect-state/v1/cluster"
	for _, tc := range []struct {
		name, transport, legacyBearer, url string
	}{
		{"auto with cookie", "auto", "", webURL},
		{"auto with bearer", "auto", "retired-bearer", webURL},
		{"explicit web", "web", "retired-bearer", webURL},
		{"explicit connect", "connect", "retired-bearer", connectURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SPOTPLAY_ACCESS_TOKEN", tc.legacyBearer)
			old := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = old })
			calls := 0
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.String() != tc.url {
					t.Error("request sent to the wrong endpoint")
				}
				if req.Header.Get("Authorization") != "Bearer "+token || req.Header.Get("Cookie") != "" {
					t.Error("expected stored OAuth bearer and no cookie")
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})
			if _, err := Execute(t.Context(), r, tc.transport, false, io.Discard); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Errorf("sent %d requests, want 1", calls)
			}
		})
	}
}

func TestExecuteRequiresStoredOAuth(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "retired-bearer")
	t.Setenv("SPOTPLAY_SP_DC", "retired-cookie")
	t.Setenv("SPOTPLAY_COOKIE_FILE", filepath.Join(t.TempDir(), "missing-cookie"))
	r := playerFixtureRequest(t, "devices")
	for _, transport := range []string{"auto", "web", "connect"} {
		_, err := Execute(t.Context(), r, transport, false, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Errorf("%s: want not signed in, got %v", transport, err)
		}
	}
}

func TestConnectRejectsCatalogBeforeAuthentication(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	r, err := commands.Catalog([]string{"library", "list"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Execute(t.Context(), r, "connect", false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "need the catalog backend") {
		t.Fatalf("expected a local capability error, got %v", err)
	}
}
