package cli

import (
	"context"
	"errors"
	"fmt"

	"spotplay/internal/auth"
	"spotplay/internal/config"
	"spotplay/internal/flags"
)

const setupInstructions = `Create a Web API app at https://developer.spotify.com/dashboard and register
the exact redirect URI http://127.0.0.1:43821/callback. Copy its Client ID,
not its client secret.`

const authHelp = `Authentication:
  auth         Print the Spotify OAuth URL to open in your browser
  auth login   Same as auth
  auth status  Show local OAuth status, expiry and cooldown (offline)
  auth logout  Remove credentials stored by spotplay on this computer

` + setupInstructions + `

Run 'spotplay auth' and enter the Client ID when prompted. It is saved for next time.
An existing --client-id, SPOTPLAY_CLIENT_ID or saved setting skips the prompt.
Open the printed URL on this computer and keep spotplay running until it confirms.`

func authRun(ctx context.Context, args []string, streams Streams, settings config.Settings) error {
	if len(args) == 1 {
		switch args[0] {
		case "login":
			return login(ctx, streams, settings)
		case "status":
			return authStatus(streams.Out, settings.JSON)
		case "logout":
			return auth.Logout(streams.Out)
		}
	}
	// Keep the old explicit OAuth spelling for existing scripts.
	options := flags.New("auth")
	mode := options.String("mode", "oauth", "oauth")
	if err := options.Parse(args); err != nil {
		return fmt.Errorf("%w; see 'spotplay help auth'", err)
	}
	if options.NArg() != 0 {
		return errors.New("usage: spotplay auth [login|status|logout]")
	}
	if *mode != "oauth" {
		return errors.New("only OAuth is supported; run 'spotplay auth' to sign in")
	}
	return login(ctx, streams, settings)
}

func login(ctx context.Context, streams Streams, settings config.Settings) error {
	clientID, err := resolveClientID(ctx, streams, settings)
	if err != nil {
		return err
	}
	return auth.Login(ctx, streams.Out, clientID)
}
