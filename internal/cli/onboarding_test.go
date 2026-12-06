package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"spotplay/internal/config"
	"spotplay/internal/testutil"
)

func onboardingSettings(t *testing.T, args ...string) config.Settings {
	t.Helper()
	fs := newRootCommand(Streams{Out: io.Discard, Err: io.Discard}).PersistentFlags()
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	s, err := config.Load(fs)
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil || got != publicID {
		t.Fatalf("first login: %q, %v", got, err)
	}
	for _, want := range []string{
		"developer.spotify.com/dashboard",
		"127.0.0.1:43821/callback",
		"Client ID:",
		settings.Path,
	} {
		if !strings.Contains(notices.String(), want) {
			t.Errorf("missing onboarding instruction %q", want)
		}
	}
	// Signing out clears OAuth credentials, not the application's public settings.
	if err := Run(t.Context(), []string{"auth", "logout"}, Streams{Out: io.Discard, Err: io.Discard}); err != nil {
		t.Fatal(err)
	}
	settings = onboardingSettings(t)
	notices.Reset()
	got, err = resolveClientID(t.Context(), Streams{Err: &notices}, settings)
	if err != nil || got != publicID || notices.Len() != 0 {
		t.Fatalf("saved client ID not reused silently: %v", err)
	}
}

func TestInteractiveAuthDispatch(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	for _, args := range [][]string{{"auth"}, {"auth", "login"}} {
		var notices bytes.Buffer
		streams := Streams{Terminal: strings.NewReader("\n"), Out: io.Discard, Err: &notices}
		err := Run(t.Context(), args, streams)
		if err == nil || !strings.Contains(notices.String(), "sp_dc cookie:") {
			t.Errorf("%v did not offer interactive onboarding", args)
		}
		if strings.Contains(notices.String(), `\n`) {
			t.Errorf("%v prompt contains an escaped newline: %q", args, notices.String())
		}
	}
	{
		var notices bytes.Buffer
		streams := Streams{Terminal: strings.NewReader("\n"), Out: io.Discard, Err: &notices}
		err := Run(t.Context(), []string{"auth", "--mode=oauth"}, streams)
		if err == nil || !strings.Contains(notices.String(), "Spotify Client ID:") {
			t.Error("oauth mode did not offer interactive onboarding")
		}
	}
	for _, action := range []string{"status", "help", "logout"} {
		input := strings.NewReader("unused\n")
		var notices bytes.Buffer
		streams := Streams{Terminal: input, Out: io.Discard, Err: &notices}
		err := Run(t.Context(), []string{"auth", action}, streams)
		if err != nil || notices.Len() != 0 || input.Len() != len("unused\n") {
			t.Errorf("auth %s should not prompt: %v", action, err)
		}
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
		if err != nil || got != tc.id || notices.Len() != 0 {
			t.Errorf("%v: expected silent override, got %q: %v", tc.args, got, err)
		}
		if _, err := os.Stat(settings.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("onboarding wrote a config for a supplied client ID")
		}
	}
}

func TestInvalidOrMissingPromptAnswer(t *testing.T) {
	testutil.Home(t)
	settings := onboardingSettings(t)
	for _, input := range []string{"", "  \n", "not a client id\n", strings.Repeat("a", 300) + "\n"} {
		streams := Streams{Terminal: strings.NewReader(input), Err: io.Discard}
		if _, err := resolveClientID(t.Context(), streams, settings); err == nil {
			t.Fatal("invalid input was accepted")
		}
		if _, err := os.Stat(settings.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unsuccessful prompt left a config file")
		}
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
	if _, err := io.WriteString(writer, "partial"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("cancel did not stop onboarding")
	}
	if _, err := os.Stat(settings.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("canceled prompt left a config file")
	}
}
