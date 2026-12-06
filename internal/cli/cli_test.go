package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

func TestAuthDispatchCLI(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"auth"}, "sp_dc cookie configured"},
		{[]string{"auth", "login"}, "sp_dc cookie configured"},
		{[]string{"auth", "--mode", "cookies"}, "sp_dc cookie configured"},
		{[]string{"auth", "login", "--mode", "cookies"}, "sp_dc cookie configured"},
		{[]string{"auth", "--mode", "oauth"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"auth", "login", "--mode", "oauth"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"--auth-mode=oauth", "auth", "login"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"auth", "login", "--auth-mode=oauth"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"--auth-mode=oauth", "auth", "--mode=cookies"}, "sp_dc cookie configured"},
		{[]string{"--auth-mode=oauth", "auth", "login", "--mode=cookies"}, "sp_dc cookie configured"},
		{[]string{"auth", "--mode", "spdc"}, "auth --mode must be cookies or oauth"},
		{[]string{"auth", "login", "status"}, "unknown command"},
		{[]string{"auth", "--browser", "chrome"}, "unknown flag"},
		{[]string{"auth", "--profile", "Default"}, "unknown flag"},
		{[]string{"search", "help"}, "not signed in"},
	} {
		err := Run(context.Background(), tc.args, Streams{Out: io.Discard, Err: io.Discard})
		assert.ErrorContains(t, err, tc.want, "args %q", tc.args)
	}
}

func TestHelpAndStatus(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "Available Commands"},
		{[]string{"--help"}, "--config"},
		{[]string{"--help"}, "--version"},
		{[]string{"help", "auth"}, "http://127.0.0.1:43821/callback"},
		{[]string{"help", "version"}, "Print the version"},
		{[]string{"version", "--help"}, "Print the version"},
		{[]string{"library"}, "contains"},
		{[]string{"library", "list", "--help"}, "--type"},
		{[]string{"help", "queue", "add"}, "--device"},
		{[]string{"--json", "auth", "status"}, `"configured":false`},
		{[]string{"auth", "status", "--json"}, `"configured":false`},
		{[]string{"auth", "status"}, "Credential source: not configured"},
		{[]string{"auth", "logout"}, "Signed out"},
		{[]string{"help", "auth"}, "cookies by default"},
		{[]string{"help", "auth", "login"}, "--mode"},
		{nil, "Control playback interactively"},
		{[]string{"help", "tui"}, "--theme"},
		{[]string{"tui", "--help"}, "--image-protocol"},
	} {
		var out bytes.Buffer
		err := Run(context.Background(), tc.args, Streams{Out: &out, Err: io.Discard})
		assert.NoError(t, err, "args %q", tc.args)
		assert.Contains(t, out.String(), tc.want, "args %q", tc.args)
	}
}

func TestTUINeedsCookieLogin(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	err := Run(context.Background(), []string{"tui"}, Streams{Out: io.Discard, Err: io.Discard})
	assert.ErrorContains(t, err, "needs the web session login")

	config, err := os.UserConfigDir()
	require.NoError(t, err)
	writeAuthStatusFixture(t, filepath.Join(config, "spotplay", "oauth.json"),
		`{"client_id":"fixture","access_token":"a","refresh_token":"r","expires_at":"2030-01-01T00:00:00Z"}`)
	err = Run(context.Background(), []string{"tui"}, Streams{Out: io.Discard, Err: io.Discard})
	assert.ErrorContains(t, err, "--mode cookies", "OAuth alone isn't enough")
}

func TestTUIChecksSettingsAndTerminal(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	config, err := os.UserConfigDir()
	require.NoError(t, err)
	writeAuthStatusFixture(t, filepath.Join(config, "spotplay", "sp_dc.json"),
		`{"sp_dc":"fixture-cookie","access_token":"fixture-access","expires_at":"2030-01-01T00:00:00Z"}`)
	for _, tc := range []struct {
		args []string
		env  map[string]string
		want string
	}{
		{[]string{"tui"}, nil, "needs a terminal"},
		{[]string{"tui", "--theme", "gruvbox-light", "--image-protocol", "none"}, nil, "needs a terminal"},
		{[]string{"tui", "--theme", "neon"}, nil, "unknown theme"},
		{[]string{"tui", "--image-protocol", "sixel"}, nil, "unknown image protocol"},
		{[]string{"tui"}, map[string]string{"SPOTPLAY_THEME": "neon"}, "unknown theme"},
		{[]string{"tui", "extra"}, nil, "unknown command"},
	} {
		for key, value := range tc.env {
			t.Setenv(key, value)
		}
		err := Run(context.Background(), tc.args, Streams{Out: io.Discard, Err: io.Discard})
		assert.ErrorContains(t, err, tc.want, "args %q env %v", tc.args, tc.env)
		for key := range tc.env {
			t.Setenv(key, "")
		}
	}
}

func TestHelpAndCompletionIgnoreConfig(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	t.Setenv("SPOTPLAY_CONFIG", "missing.toml")
	for _, tc := range []struct{ command, want string }{
		{"auth help", "cookies by default"},
		{"auth login --help", "--mode"},
		{"library --help", "contains"},
		{"help playlist items", "spotplay playlist items PLAYLIST"},
		{"queue add --help", "--device"},
		{"completion bash", "__start_spotplay"},
	} {
		args := strings.Fields(tc.command)
		var out bytes.Buffer
		err := Run(t.Context(), args, Streams{Out: &out, Err: io.Discard})
		assert.NoError(t, err, "args %q", args)
		assert.Contains(t, out.String(), tc.want, "args %q", args)
	}
}

func TestPersistentFlagPrecedence(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	t.Setenv("SPOTPLAY_JSON", "true")
	var out bytes.Buffer
	args := []string{"auth", "--json=false", "status"}
	require.NoError(t, Run(t.Context(), args, Streams{Out: &out, Err: io.Discard}))
	require.Contains(t, out.String(), "Credential source: not configured",
		"--json=false did not override SPOTPLAY_JSON")
}

func TestVersion(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	// Version must not read settings, so an unreadable --config is ignored.
	for _, args := range [][]string{
		{"version"},
		{"--version"},
		{"--config", "missing.toml", "version"},
		{"--version", "play"},
	} {
		var out bytes.Buffer
		err := Run(context.Background(), args, Streams{Out: &out, Err: io.Discard})
		got := out.String()
		assert.NoError(t, err, "args %q", args)
		assert.True(t, strings.HasPrefix(got, "spotplay "), "args %q: output %q", args, got)
		assert.Contains(t, got, runtime.Version(), "args %q", args)
	}
	err := Run(context.Background(), []string{"version", "extra"}, Streams{Out: io.Discard, Err: io.Discard})
	assert.ErrorContains(t, err, "unknown command")
}
