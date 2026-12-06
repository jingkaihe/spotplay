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

func TestOAuthOnlyCLI(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"auth"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"auth", "login"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"auth", "--mode", "oauth"}, "SPOTPLAY_CLIENT_ID"},
		{[]string{"auth", "--mode", "cookies"}, "only OAuth"},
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
		{[]string{"--help"}, "--config"},
		{[]string{"--help"}, "--version"},
		{[]string{"help", "auth"}, "http://127.0.0.1:43821/callback"},
		{[]string{"help", "version"}, "Print the version"},
		{[]string{"version", "--help"}, "Print the version"},
		{[]string{"library", "list", "--help"}, "library contains"},
		{[]string{"--json", "auth", "status"}, `"configured":false`},
		{[]string{"auth", "logout"}, "Signed out"},
	} {
		var out bytes.Buffer
		err := Run(context.Background(), tc.args, Streams{Out: &out, Err: io.Discard})
		if err != nil || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v: output %q, error %v", tc.args, out.String(), err)
		}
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
	if err == nil || !strings.Contains(err.Error(), "no arguments") {
		t.Errorf("version extra: got %v", err)
	}
}
