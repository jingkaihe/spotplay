package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"spotplay/internal/auth"
	"spotplay/internal/config"
)

// spdcSteps explains where to find the sp_dc cookie. The login prompt and
// 'spotplay help auth' both show it.
const spdcSteps = `To sign in with your Spotify web session:
  1. Sign in at https://open.spotify.com in your browser.
  2. Open DevTools > Application > Cookies > https://open.spotify.com
     (Storage > Cookies in Firefox and Safari).
  3. Copy the value of the sp_dc cookie.`

const spdcStorage = `spotplay saves only the cookie value, readable only by you, in
~/Library/Application Support/spotplay/sp_dc.json on macOS or
$XDG_CONFIG_HOME/spotplay/sp_dc.json on Linux.`

const setupInstructions = `Create a Web API app at https://developer.spotify.com/dashboard and register
the exact redirect URI http://127.0.0.1:43821/callback. Copy its Client ID,
not its client secret.`

const authHelp = `Sign in or manage local credentials. Without a subcommand, auth signs in
using the configured mode (cookies by default).

` + spdcSteps + `

` + spdcStorage + `

` + setupInstructions + `

Run 'spotplay auth --mode cookies' to sign in with the sp_dc cookie. Spotify
verifies it before it is saved. For OAuth, run 'spotplay auth --mode oauth' or
set SPOTPLAY_AUTH_MODE=oauth to make it the default. To revoke sp_dc, sign out
of open.spotify.com in your browser; to revoke OAuth, remove the app from your
Spotify account settings.`

func newAuthCommand(streams Streams) *cobra.Command {
	cmd := newLoginCommand("auth", "Sign in or manage local credentials", streams)
	cmd.Long = authHelp
	login := newLoginCommand("login", "Sign in to Spotify", streams)
	login.Long = authHelp
	cmd.AddCommand(login, &cobra.Command{
		Use:   "status",
		Short: "Show local credentials, expiry, and cooldown (offline)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := loadSettings(cmd)
			if err != nil {
				return err
			}
			return authStatus(cmd.OutOrStdout(), settings.JSON)
		},
	}, &cobra.Command{
		Use:   "logout",
		Short: "Remove credentials stored by spotplay on this computer",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return auth.Logout(cmd.OutOrStdout())
		},
	}, &cobra.Command{
		Use:   "help",
		Short: "Show authentication help",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Parent().Help()
		},
	})
	return cmd
}

func newLoginCommand(use, short string, streams Streams) *cobra.Command {
	var mode string
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := loadSettings(cmd)
			if err != nil {
				return err
			}
			selected := settings.AuthMode
			if cmd.Flags().Changed("mode") {
				selected = mode
			}
			switch selected {
			case config.AuthModeCookies:
				return cookieLogin(cmd.Context(), streams)
			case config.AuthModeOAuth:
				return oauthLogin(cmd.Context(), streams, settings)
			default:
				return errors.New("auth --mode must be cookies or oauth")
			}
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "", "login mode: cookies or oauth (overrides --auth-mode)")
	return cmd
}

func cookieLogin(ctx context.Context, streams Streams) error {
	cookie, err := auth.SPDCCookie()
	if err != nil {
		return err
	}
	if cookie != "" {
		return auth.SPDCLogin(ctx, streams.Out, cookie)
	}
	// An explicit pasted cookie beats the browser import; offer the import
	// only when nothing is configured and a terminal can confirm it.
	if streams.Terminal != nil && os.Getenv("SPOTPLAY_NO_BROWSER_IMPORT") == "" {
		if err := loginFromChrome(ctx, streams); err == nil {
			return nil
		} else if !errors.Is(err, auth.ErrNoBrowserCookie) {
			return err
		}
	}
	if streams.Terminal == nil {
		return errors.New("no sp_dc cookie configured; run \"spotplay auth\" in a terminal, " +
			"or set SPOTPLAY_SP_DC / SPOTPLAY_COOKIE_FILE for non-interactive use")
	}
	path, err := auth.SPDCPath()
	if err != nil {
		return err
	}
	prompt := spdcSteps + "\n\n" +
		"spotplay saves only the cookie value, readable only by you, at\n" +
		"  " + path + "\n\n" +
		"Paste the sp_dc cookie: "
	if _, err := fmt.Fprint(streams.Err, prompt); err != nil {
		return err
	}
	value, err := promptSecret(ctx, streams.Terminal)
	if err != nil {
		return err
	}
	return auth.SPDCLogin(ctx, streams.Out, value)
}

// loginFromChrome offers to import the sp_dc cookie from Google Chrome. The
// two-phase design matters: locating the cookie only reads a copy of Chrome's
// cookie database, while decrypting needs Chrome's Keychain key and can
// trigger a macOS keychain prompt, so it happens strictly after the user
// answers yes.
func loginFromChrome(ctx context.Context, streams Streams) error {
	session, err := auth.FindChromeSPDC(ctx)
	if err != nil {
		return err
	}
	notice := fmt.Sprintf("spotplay found an sp_dc cookie for Spotify in Google Chrome (profile %q).\n"+
		"Import it? This reads the Chrome cookie store and its macOS Keychain key; "+
		"spotplay stores only the cookie. [y/N] ", session.Profile())
	if _, err := fmt.Fprint(streams.Err, notice); err != nil {
		return err
	}
	answer, err := promptConfirm(ctx, streams.Terminal)
	if err != nil {
		return err
	}
	if !answer {
		return auth.ErrNoBrowserCookie // Fall back to the manual paste prompt.
	}
	cookie, err := session.Decrypt(ctx)
	if err != nil {
		return err
	}
	return auth.SPDCLogin(ctx, streams.Out, cookie)
}

// promptConfirm reads a yes/no answer; empty input and EOF mean no.
func promptConfirm(ctx context.Context, terminal io.Reader) (bool, error) {
	type answer struct {
		line string
		err  error
	}
	result := make(chan answer, 1)
	go func() {
		reader := bufio.NewReaderSize(terminal, 256)
		line, err := reader.ReadString('\n')
		result <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case a := <-result:
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if a.err != nil && !errors.Is(a.err, io.EOF) {
			return false, errors.New("could not read the answer; enter y or n")
		}
		switch strings.ToLower(strings.TrimSpace(a.line)) {
		case "y", "yes":
			return true, nil
		default:
			return false, nil
		}
	}
}
func oauthLogin(ctx context.Context, streams Streams, settings config.Settings) error {
	clientID, err := resolveClientID(ctx, streams, settings)
	if err != nil {
		return err
	}
	return auth.Login(ctx, streams.Out, clientID)
}

// promptSecret reads one line; the value is a long-lived cookie, so nothing is
// printed back.
func promptSecret(ctx context.Context, terminal io.Reader) (string, error) {
	type answer struct {
		line string
		err  error
	}
	result := make(chan answer, 1)
	go func() {
		reader := bufio.NewReaderSize(terminal, 4096)
		line, err := reader.ReadString('\n')
		result <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a := <-result:
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if a.err != nil && !errors.Is(a.err, io.EOF) {
			return "", errors.New("could not read the cookie; enter one short line")
		}
		value := strings.TrimSpace(a.line)
		if value == "" {
			return "", errors.New("no cookie entered; setup canceled")
		}
		return value, nil
	}
}
