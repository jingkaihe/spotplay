package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

func authStatusTestHome(t *testing.T) {
	t.Helper()
	testutil.Home(t) // isolates and checks both OS credential directories
	testutil.NoHTTP(t)
}

func authStatusOutput(t *testing.T, jsonMode bool) string {
	t.Helper()
	var out strings.Builder
	require.NoError(t, authStatus(&out, jsonMode))
	text := out.String()
	for _, private := range []string{"canary-", "browser-", os.Getenv("HOME")} {
		require.NotContains(t, text, private, "status disclosed private fixture data")
	}
	return text
}

type statusExpectation struct {
	source, expiry, issue string
	configured            bool
}

func checkAuthStatus(t *testing.T, want statusExpectation) {
	t.Helper()
	var report struct {
		Source     string             `json:"source"`
		Configured bool               `json:"configured"`
		Expiry     string             `json:"cached_token_expires_at"`
		Issue      string             `json:"issue"`
		Validation string             `json:"server_validation"`
		Cooldown   authCooldownStatus `json:"api_cooldown"`
	}
	decoder := json.NewDecoder(strings.NewReader(authStatusOutput(t, true)))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&report))
	got := statusExpectation{
		source:     report.Source,
		expiry:     report.Expiry,
		issue:      report.Issue,
		configured: report.Configured,
	}
	require.Equal(t, want, got, "JSON credential status")
	require.Equal(t, "not checked", report.Validation)
	require.Equal(t, "none", report.Cooldown.State)

	state := "not configured"
	if want.configured {
		state = "configured"
	}
	expiry := want.expiry
	if expiry == "" {
		expiry = "unknown"
	}
	lines := []string{
		"Credential source: " + want.source,
		"Local credentials: " + state,
		"Spotify server validation: not checked",
		"Cached token expiry: " + expiry,
	}
	if want.issue != "" {
		lines = append(lines, want.issue)
	}
	lines = append(lines, "Spotify API cooldown: none")
	assert.Equal(t, strings.Join(lines, "\n")+"\n", authStatusOutput(t, false), "human status")
}

func writeAuthStatusFixture(t *testing.T, path, contents string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0600))
}

func TestAuthStatusMissing(t *testing.T) {
	authStatusTestHome(t)
	checkAuthStatus(t, statusExpectation{source: "not configured"})
	config, err := os.UserConfigDir()
	require.NoError(t, err)
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	for _, base := range []string{config, cache} {
		_, err = os.Stat(filepath.Join(base, "spotplay"))
		require.ErrorIs(t, err, os.ErrNotExist, "status should not create config or cache directories")
	}
}

func TestAuthStatusCredential(t *testing.T) {
	authStatusTestHome(t)
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "canary-override")
	config, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(config, "spotplay", "oauth.json")
	writeAuthStatusFixture(t, path, "canary-broken-json")
	checkAuthStatus(t, statusExpectation{source: "OAuth", issue: "Saved OAuth credential is unreadable or invalid."})

	// An expired access token is still a configured OAuth credential. Status
	// must report the cached expiry, not refresh the token or expose its fields.
	writeAuthStatusFixture(t, path, `{
		"client_id":"canary-client", "access_token":"canary-access",
		"refresh_token":"canary-refresh", "expires_at":"2020-09-13T13:26:40+01:00"
	}`)
	checkAuthStatus(t, statusExpectation{source: "OAuth", configured: true, expiry: "2020-09-13T12:26:40Z"})
}

func TestAuthStatusCooldown(t *testing.T) {
	authStatusTestHome(t)
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	deadline := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	marker := filepath.Join(cache, "spotplay", "web-api-backoff", strconv.FormatInt(deadline.UnixMilli(), 10))
	writeAuthStatusFixture(t, marker, "")

	var report struct {
		Cooldown authCooldownStatus `json:"api_cooldown"`
	}
	require.NoError(t, json.Unmarshal([]byte(authStatusOutput(t, true)), &report))
	got := report.Cooldown
	require.Equal(t, "active", got.State)
	require.NotNil(t, got.Until)
	// A zero delta requires the same instant, like time.Time.Equal.
	require.WithinDuration(t, deadline, *got.Until, 0)
	require.Positive(t, got.RetryAfterSeconds)
	human := authStatusOutput(t, false)
	require.Contains(t, human, "Spotify API cooldown: active until "+deadline.Format(time.RFC3339Nano))
	require.Contains(t, human, "seconds remaining")
	for _, want := range []string{"Wait the full delay", "persists", "spotplay help auth"} {
		assert.Contains(t, got.Advice, want)
		assert.Contains(t, human, want)
	}
}

func TestAuthStatusSPDC(t *testing.T) {
	authStatusTestHome(t)
	config, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(config, "spotplay", "sp_dc.json")
	writeAuthStatusFixture(t, path, `{"sp_dc":"canary-cookie","access_token":"canary-access","expires_at":"2030-01-01T00:00:00Z"}`)
	checkAuthStatus(t, statusExpectation{source: "sp_dc", configured: true, expiry: "2030-01-01T00:00:00Z"})
	writeAuthStatusFixture(t, path, "canary-broken")
	checkAuthStatus(t, statusExpectation{source: "sp_dc", issue: "Saved sp_dc credential is unreadable or invalid."})
}

func TestDescribeAuthCooldown(t *testing.T) {
	now := time.Unix(1600000000, 0).UTC()
	deadline := now.Add(2*time.Second + time.Millisecond)
	got := describeAuthCooldown(now, deadline, nil)
	require.Equal(t, int64(3), got.RetryAfterSeconds, "rounded the cooldown down")
	got = describeAuthCooldown(now, deadline, errors.New("canary-private-path"))
	require.Equal(t, "unknown", got.State, "did not safely report unreadable cooldown")
	require.NotContains(t, got.Advice, "canary-", "did not safely report unreadable cooldown")
}
