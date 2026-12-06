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
func seedSPDC(t *testing.T, accessToken string) {
	t.Helper()
	base, err := os.UserConfigDir()
	require.NoError(t, err)
	dir := filepath.Join(base, "spotplay")
	require.NoError(t, os.MkdirAll(dir, 0700))
	data, err := json.Marshal(map[string]string{
		"sp_dc":        "test-cookie",
		"access_token": accessToken,
		"expires_at":   time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sp_dc.json"), data, 0600))
}

func TestExecuteRoutes(t *testing.T) {
	testutil.Home(t)
	const token = "test-stored-token"
	seedSPDC(t, token)
	search, err := json.Marshal(pfTracksPage())
	require.NoError(t, err)
	for _, tc := range []struct {
		name, args, method, url, body string
	}{
		{"player", "devices", http.MethodGet, "https://spclient.wg.spotify.com/connect-state/v1/cluster", "{}"},
		{"catalog", "search fixture", http.MethodPost, pathfinderURL, string(search)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = old })
			calls := 0
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				assert.Equal(t, tc.method, req.Method)
				assert.Equal(t, tc.url, req.URL.String())
				assert.Equal(t, "Bearer "+token, req.Header.Get("Authorization"),
					"expected the stored web-player bearer")
				assert.Empty(t, req.Header.Get("Cookie"))
				body := io.NopCloser(strings.NewReader(tc.body))
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})
			_, err := Execute(t.Context(), playerFixtureRequest(t, tc.args), false, io.Discard)
			require.NoError(t, err)
			assert.Equal(t, 1, calls)
		})
	}
}

func TestExecuteRequiresLogin(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	// Login cookies in the environment are read only by 'spotplay auth'.
	t.Setenv("SPOTPLAY_SP_DC", "login-only-cookie")
	for _, args := range []string{"devices", "library list"} {
		_, err := Execute(t.Context(), playerFixtureRequest(t, args), false, io.Discard)
		assert.ErrorContains(t, err, "not signed in", args)
	}
}
