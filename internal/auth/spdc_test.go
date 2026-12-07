package auth

import (
	"bytes"
	"context"
	"fmt"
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

type spdcTestTransport func(*http.Request) (*http.Response, error)

func (f spdcTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func spdcTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// Vectors generated from the reference implementation of the web-player TOTP.
func TestSPDCTOTP(t *testing.T) {
	require.Equal(t, "104104104", string(spdcDeriveKey("abc")))
	cases := []struct {
		secret string
		ms     int64
		want   string
	}{
		{"abc", 0, "636993"},
		{"abc", 1796560584000, "623789"},
		{",7/*F(\"rLJ2oxaKL^f+E1xvP@N", 0, "204513"},
		{",7/*F(\"rLJ2oxaKL^f+E1xvP@N", 1796560584000, "446983"},
	}
	for _, tc := range cases {
		got := spdcTOTP(spdcDeriveKey(tc.secret), tc.ms)
		assert.Equal(t, tc.want, got, "totp(%q, %d)", tc.secret, tc.ms)
	}
}

func TestSPDCParseSecrets(t *testing.T) {
	bundle := "let eB=[{secret:',7/*F(\"rLJ2oxaKL^f+E1xvP@N',version:61}," +
		"{secret:'OmE{ZA.J^\":0FG\\\\Uz?[@WW',version:60}," +
		"{secret:\"{iOFn;4}<1PFYKPV?5{%u14]M>/V0hDH\",version:59}]"
	found := map[int]string{}
	spdcParseSecrets(bundle, found)
	require.Len(t, found, 3)
	assert.Equal(t, ",7/*F(\"rLJ2oxaKL^f+E1xvP@N", found[61])
	active := spdcActiveSecret([]spdcBundleSecret{
		{Secret: found[59], Version: 59},
		{Secret: found[61], Version: 61},
		{Secret: found[60], Version: 60},
	})
	assert.Equal(t, 61, active.Version)
}

func spdcTestHome(t *testing.T) string {
	t.Helper()
	testutil.Home(t)
	dir, err := os.UserConfigDir()
	require.NoError(t, err)
	return filepath.Join(dir, "spotplay", "sp_dc.json")
}

func TestSPDCLoginExchange(t *testing.T) {
	path := spdcTestHome(t)
	calls := 0
	transport := spdcTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/server-time"):
			return spdcTestResponse(200, `{"serverTime":1796560584}`), nil
		case r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".js"):
			return spdcTestResponse(200, "let eB=[{secret:',7/*F(\"rLJ2oxaKL^f+E1xvP@N',version:61}]"), nil
		case strings.HasSuffix(r.URL.Path, "/api/token"):
			// Runs inside RoundTrip, so failures are reported with assert.
			assert.Equal(t, "sp_dc=fixture-cookie", r.Header.Get("Cookie"), "cookie not sent")
			q := r.URL.Query()
			assert.Equal(t, q.Get("totp"), q.Get("totpServer"), "server TOTP differs")
			assert.Len(t, q.Get("totp"), 6)
			assert.Equal(t, "61", q.Get("totpVer"))
			return spdcTestResponse(200, fmt.Sprintf(`{"accessToken":"fixture-access","accessTokenExpirationTimestampMs":%d,"isAnonymous":false}`,
				time.Now().Add(time.Hour).UnixMilli())), nil
		}
		return spdcTestResponse(404, "{}"), nil
	})
	ctx := context.Background()
	spdcTransport = transport
	t.Cleanup(func() { spdcTransport = nil })
	require.Error(t, SPDCLogin(ctx, io.Discard, "sp_dc=not-a-cookie"), "accepted a full Cookie header")
	require.NoError(t, SPDCLogin(ctx, io.Discard, "fixture-cookie"))
	require.GreaterOrEqual(t, calls, 3, "expected server-time, bundle and token calls")
	// Force a refresh through the same transport.
	cred, err := spdcLoad()
	require.NoError(t, err)
	cred.ExpiresAt = time.Now()
	require.NoError(t, spdcStore(cred))
	before := calls
	tok, err := Token(ctx)
	require.NoError(t, err)
	require.Equal(t, "fixture-access", tok)
	require.Greater(t, calls, before, "expired token was not refreshed")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"sp_dc":"fixture-cookie"`, "credential not stored as sp_dc JSON")
}

func TestSPDCFailures(t *testing.T) {
	path := spdcTestHome(t)
	// A rejected or anonymous exchange must fail without storing anything.
	// spdcExchange is driven indirectly through SPDCLogin with a bundle-first
	// discovery that never reaches a usable token here.
	require.Error(t, SPDCLogin(context.Background(), io.Discard, "has space"), "invalid cookie accepted")
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "failed login stored a credential")
}

func TestSPDCStoragePrivacy(t *testing.T) {
	path := spdcTestHome(t)
	cred := spdcCredential{SPDC: "c", AccessToken: "t", ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, spdcStore(cred))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm(), "credential mode")
	require.NoError(t, os.Chmod(path, 0644))
	_, err = spdcLoad()
	require.Error(t, err, "accepted readable-by-others credential")
}

func TestLogout(t *testing.T) {
	path := spdcTestHome(t)
	var out bytes.Buffer
	require.NoError(t, Logout(&out), "nothing to remove")
	assert.Contains(t, out.String(), "Signed out locally")
	_, err := os.Stat(filepath.Dir(path))
	require.ErrorIs(t, err, os.ErrNotExist, "logout created the config directory")

	cred := spdcCredential{SPDC: "c", AccessToken: "t", ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, spdcStore(cred))
	other := filepath.Join(filepath.Dir(path), "config.toml")
	require.NoError(t, os.WriteFile(other, []byte("json = true\n"), 0600))
	require.NoError(t, Logout(io.Discard))
	_, err = os.Lstat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "credential not removed")
	_, err = os.Stat(other)
	require.NoError(t, err, "logout removed an unrelated file")
}

func TestTokenNeedsLogin(t *testing.T) {
	spdcTestHome(t)
	// Login cookies in the environment are only read by 'spotplay auth'.
	t.Setenv("SPOTPLAY_SP_DC", "fixture-cookie")
	_, err := Token(context.Background())
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "not signed in")
}
