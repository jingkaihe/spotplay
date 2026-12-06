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
	if err := authStatus(&out, jsonMode); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, private := range []string{"canary-", "browser-", os.Getenv("HOME")} {
		if strings.Contains(text, private) {
			t.Fatal("status disclosed private fixture data")
		}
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
	if err := decoder.Decode(&report); err != nil {
		t.Fatal(err)
	}
	got := statusExpectation{
		source:     report.Source,
		expiry:     report.Expiry,
		issue:      report.Issue,
		configured: report.Configured,
	}
	if got != want {
		t.Fatalf("JSON credential status: got %+v, want %+v", got, want)
	}
	if report.Validation != "not checked" || report.Cooldown.State != "none" {
		t.Fatalf("unexpected validation %q or cooldown %q", report.Validation, report.Cooldown.State)
	}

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
	if got := authStatusOutput(t, false); got != strings.Join(lines, "\n")+"\n" {
		t.Errorf("unexpected human status: %s", got)
	}
}

func writeAuthStatusFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAuthStatusMissing(t *testing.T) {
	authStatusTestHome(t)
	checkAuthStatus(t, statusExpectation{source: "not configured"})
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{config, cache} {
		if _, err := os.Stat(filepath.Join(base, "spotplay")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("status should not create config or cache directories")
		}
	}
}

func TestAuthStatusCredential(t *testing.T) {
	authStatusTestHome(t)
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "canary-override")
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	marker := filepath.Join(cache, "spotplay", "web-api-backoff", strconv.FormatInt(deadline.UnixMilli(), 10))
	writeAuthStatusFixture(t, marker, "")

	var report struct {
		Cooldown authCooldownStatus `json:"api_cooldown"`
	}
	if err := json.Unmarshal([]byte(authStatusOutput(t, true)), &report); err != nil {
		t.Fatal(err)
	}
	got := report.Cooldown
	if got.State != "active" || got.Until == nil || !got.Until.Equal(deadline) || got.RetryAfterSeconds <= 0 {
		t.Fatalf("unexpected structured cooldown: %+v", got)
	}
	human := authStatusOutput(t, false)
	if !strings.Contains(human, "Spotify API cooldown: active until "+deadline.Format(time.RFC3339Nano)) ||
		!strings.Contains(human, "seconds remaining") {
		t.Fatal("human status did not report the active cooldown")
	}
	for _, want := range []string{"Wait the full delay", "persists", "spotplay help auth"} {
		if !strings.Contains(got.Advice, want) || !strings.Contains(human, want) {
			t.Errorf("cooldown advice missing %q", want)
		}
	}
}

func TestAuthStatusSPDC(t *testing.T) {
	authStatusTestHome(t)
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(config, "spotplay", "sp_dc.json")
	writeAuthStatusFixture(t, path, `{"sp_dc":"canary-cookie","access_token":"canary-access","expires_at":"2030-01-01T00:00:00Z"}`)
	checkAuthStatus(t, statusExpectation{source: "sp_dc", configured: true, expiry: "2030-01-01T00:00:00Z"})
	writeAuthStatusFixture(t, path, "canary-broken")
	checkAuthStatus(t, statusExpectation{source: "sp_dc", issue: "Saved sp_dc credential is unreadable or invalid."})
}

func TestDescribeAuthCooldown(t *testing.T) {
	now := time.Unix(1600000000, 0).UTC()
	deadline := now.Add(2*time.Second + time.Millisecond)
	if got := describeAuthCooldown(now, deadline, nil); got.RetryAfterSeconds != 3 {
		t.Fatal("rounded the cooldown down")
	}
	got := describeAuthCooldown(now, deadline, errors.New("canary-private-path"))
	if got.State != "unknown" || strings.Contains(got.Advice, "canary-") {
		t.Fatal("did not safely report unreadable cooldown")
	}
}
