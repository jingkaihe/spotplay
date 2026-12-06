package cli

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"strings"
	"testing"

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
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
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
	} {
		var out bytes.Buffer
		err := Run(context.Background(), tc.args, Streams{Out: &out, Err: io.Discard})
		if err != nil || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v: output %q, error %v", tc.args, out.String(), err)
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
		if err != nil || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v: output %.240q, error %v; want %q", args, out.String(), err, tc.want)
		}
	}
}

func TestPersistentFlagPrecedence(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	t.Setenv("SPOTPLAY_JSON", "true")
	var out bytes.Buffer
	args := []string{"auth", "--json=false", "status"}
	if err := Run(t.Context(), args, Streams{Out: &out, Err: io.Discard}); err != nil ||
		!strings.Contains(out.String(), "Credential source: not configured") {
		t.Fatalf("%v: output %q, error %v", args, out.String(), err)
	}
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
		if err != nil || !strings.HasPrefix(got, "spotplay ") || !strings.Contains(got, runtime.Version()) {
			t.Errorf("%v: output %q, error %v", args, got, err)
		}
	}
	err := Run(context.Background(), []string{"version", "extra"}, Streams{Out: io.Discard, Err: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Errorf("version extra: got %v", err)
	}
}
