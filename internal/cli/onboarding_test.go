package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/config"
	"spotplay/internal/testutil"
)

func onboardingSettings(t *testing.T, args ...string) config.Settings {
	t.Helper()
	fs := newRootCommand(Streams{Out: io.Discard, Err: io.Discard}).PersistentFlags()
	require.NoError(t, fs.Parse(args))
	s, err := config.Load(fs)
	require.NoError(t, err)
	return s
}

func TestPromptOnceThenReuse(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	const publicID = "0123456789abcdef0123456789abcdef"
	settings := onboardingSettings(t)
	var notices bytes.Buffer
	streams := Streams{Terminal: strings.NewReader("  " + publicID + " \r\n"), Err: &notices}
	got, err := resolveClientID(t.Context(), streams, settings)
	require.NoError(t, err, "first login")
	require.Equal(t, publicID, got, "first login")
	for _, want := range []string{
		"developer.spotify.com/dashboard",
		"127.0.0.1:43821/callback",
		"Client ID:",
		settings.Path,
	} {
		assert.Contains(t, notices.String(), want, "missing onboarding instruction")
	}
	// Signing out clears OAuth credentials, not the application's public settings.
	err = Run(t.Context(), []string{"auth", "logout"}, Streams{Out: io.Discard, Err: io.Discard})
	require.NoError(t, err)
	settings = onboardingSettings(t)
	notices.Reset()
	got, err = resolveClientID(t.Context(), Streams{Err: &notices}, settings)
	require.NoError(t, err, "saved client ID not reused")
	require.Equal(t, publicID, got, "saved client ID not reused")
	require.Empty(t, notices.String(), "saved client ID not reused silently")
}

func TestInteractiveAuthDispatch(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, args := range [][]string{{"auth"}, {"auth", "login"}} {
		var notices bytes.Buffer
		streams := Streams{Terminal: strings.NewReader("\n"), Out: io.Discard, Err: &notices}
		err := Run(t.Context(), args, streams)
		assert.Error(t, err, "%q did not offer interactive onboarding", args)
		assert.Contains(t, notices.String(), "sp_dc cookie:",
			"%q did not offer interactive onboarding", args)
		assert.NotContains(t, notices.String(), `\n`, "%q prompt contains an escaped newline", args)
	}
	{
		var notices bytes.Buffer
		streams := Streams{Terminal: strings.NewReader("\n"), Out: io.Discard, Err: &notices}
		err := Run(t.Context(), []string{"auth", "--mode=oauth"}, streams)
		assert.Error(t, err, "oauth mode did not offer interactive onboarding")
		assert.Contains(t, notices.String(), "Spotify Client ID:",
			"oauth mode did not offer interactive onboarding")
	}
	for _, action := range []string{"status", "help", "logout"} {
		input := strings.NewReader("unused\n")
		var notices bytes.Buffer
		streams := Streams{Terminal: input, Out: io.Discard, Err: &notices}
		err := Run(t.Context(), []string{"auth", action}, streams)
		assert.NoError(t, err, "auth %s", action)
		assert.Empty(t, notices.String(), "auth %s should not prompt", action)
		assert.Equal(t, len("unused\n"), input.Len(), "auth %s should not read the terminal", action)
	}
}

func TestOverridesSkipPromptAndSave(t *testing.T) {
	testutil.Home(t)
	t.Setenv("SPOTPLAY_CLIENT_ID", "from-env")
	for _, tc := range []struct {
		args []string
		id   string
	}{
		{nil, "from-env"},
		{[]string{"--client-id", "from-flag"}, "from-flag"},
	} {
		settings := onboardingSettings(t, tc.args...)
		var notices bytes.Buffer
		got, err := resolveClientID(t.Context(), Streams{Err: &notices}, settings)
		assert.NoError(t, err, "args %q", tc.args)
		assert.Equal(t, tc.id, got, "args %q", tc.args)
		assert.Empty(t, notices.String(), "args %q: expected silent override", tc.args)
		_, err = os.Stat(settings.Path)
		require.ErrorIs(t, err, os.ErrNotExist, "onboarding wrote a config for a supplied client ID")
	}
}

func TestInvalidOrMissingPromptAnswer(t *testing.T) {
	testutil.Home(t)
	settings := onboardingSettings(t)
	for _, input := range []string{"", "  \n", "not a client id\n", strings.Repeat("a", 300) + "\n"} {
		streams := Streams{Terminal: strings.NewReader(input), Err: io.Discard}
		_, err := resolveClientID(t.Context(), streams, settings)
		require.Error(t, err, "invalid input %q was accepted", input)
		_, err = os.Stat(settings.Path)
		require.ErrorIs(t, err, os.ErrNotExist, "unsuccessful prompt left a config file")
	}
}

func TestCancelWhileAwaitingClientID(t *testing.T) {
	testutil.Home(t)
	settings := onboardingSettings(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		streams := Streams{Terminal: reader, Err: io.Discard}
		_, err := resolveClientID(ctx, streams, settings)
		done <- err
	}()
	// Write a partial line: the prompt is now waiting for its terminator.
	_, err := io.WriteString(writer, "partial")
	require.NoError(t, err)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled, "cancel did not stop onboarding")
	_, err = os.Stat(settings.Path)
	require.ErrorIs(t, err, os.ErrNotExist, "canceled prompt left a config file")
}
