package cli

import (
	"bytes"
	"context"
	"io"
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
		{[]string{"help", "auth"}, "http://127.0.0.1:43821/callback"},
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
