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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Seed the on-disk credential independently of auth's implementation.
func seedOAuth(t *testing.T, accessToken string) {
	t.Helper()
	base, err := os.UserConfigDir()
	require.NoError(t, err)
	dir := filepath.Join(base, "spotplay")
	require.NoError(t, os.MkdirAll(dir, 0700))
	data, err := json.Marshal(map[string]string{
		"client_id":     "test-client",
		"access_token":  accessToken,
		"refresh_token": "test-refresh",
		"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "oauth.json"), data, 0600))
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
				assert.Equal(t, http.MethodGet, req.Method)
				assert.Equal(t, tc.url, req.URL.String())
				assert.Equal(t, "Bearer "+token, req.Header.Get("Authorization"),
					"expected the stored OAuth bearer")
				assert.Empty(t, req.Header.Get("Cookie"))
				body := io.NopCloser(strings.NewReader("{}"))
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})
			_, err := Execute(t.Context(), r, tc.transport, false, io.Discard)
			require.NoError(t, err)
			assert.Equal(t, 1, calls)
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
		assert.ErrorContains(t, err, "not signed in", transport)
	}
}

func TestConnectRejectsCatalogBeforeAuthentication(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	r, err := testutil.BuildRequest([]string{"library", "list"})
	require.NoError(t, err)
	_, err = Execute(t.Context(), r, "connect", false, io.Discard)
	require.ErrorContains(t, err, "need the catalog backend")
}
