package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"spotplay/internal/auth"
	"spotplay/internal/config"
	"spotplay/internal/flags"
)

const authHelp = `Authentication:
  auth         Print the Spotify OAuth URL to open in your browser
  auth login   Same as auth
  auth status  Show local OAuth status, expiry and cooldown (offline)
  auth logout  Remove credentials stored by spotplay on this computer

Create a Web API app at https://developer.spotify.com/dashboard and register
the exact redirect URI http://127.0.0.1:43821/callback. Set SPOTPLAY_CLIENT_ID
to the app's Client ID; no client secret is needed. Run 'spotplay auth' and
open the printed URL on the same computer. Keep the CLI running until it confirms.`

func authRun(ctx context.Context, args []string, out io.Writer, settings config.Settings) error {
	if len(args) == 1 {
		switch args[0] {
		case "login":
			return auth.Login(ctx, out, settings.ClientID)
		case "status":
			return authStatus(out, settings.JSON)
		case "logout":
			return auth.Logout(out)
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
	return auth.Login(ctx, out, settings.ClientID)
}
