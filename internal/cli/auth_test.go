package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"spotplay/internal/testutil"
)

func TestInteractiveAuthDispatch(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, args := range [][]string{{"auth"}, {"auth", "login"}} {
		var notices bytes.Buffer
		streams := Streams{Terminal: strings.NewReader("\n"), Out: &bytes.Buffer{}, Err: &notices}
		err := Run(t.Context(), args, streams)
		assert.Error(t, err, "%q did not offer interactive sign-in", args)
		assert.Contains(t, notices.String(), "sp_dc cookie:",
			"%q did not offer interactive sign-in", args)
		assert.NotContains(t, notices.String(), `\n`, "%q prompt contains an escaped newline", args)
	}
	for _, action := range []string{"status", "help", "logout"} {
		input := strings.NewReader("unused\n")
		var notices bytes.Buffer
		streams := Streams{Terminal: input, Out: &bytes.Buffer{}, Err: &notices}
		err := Run(t.Context(), []string{"auth", action}, streams)
		assert.NoError(t, err, "auth %s", action)
		assert.Empty(t, notices.String(), "auth %s should not prompt", action)
		assert.Equal(t, len("unused\n"), input.Len(), "auth %s should not read the terminal", action)
	}
}
