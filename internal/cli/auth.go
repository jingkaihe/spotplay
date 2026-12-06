package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"spotplay/internal/auth"
	"spotplay/internal/config"
	"spotplay/internal/flags"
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

const authHelp = `Authentication:
  auth                       Sign in with the sp_dc cookie (default)
  auth login                 Same as auth
  auth login --mode oauth    Sign in with Spotify OAuth (PKCE) instead
  auth status                Show local credentials, expiry and cooldown (offline)
  auth logout                Remove credentials stored by spotplay on this computer

` + spdcSteps + `

` + spdcStorage + `

` + setupInstructions + `

Run 'spotplay auth' to paste the sp_dc cookie. It is verified against Spotify
before it is saved. OAuth remains available with 'spotplay auth --mode oauth';
set SPOTPLAY_AUTH_MODE=oauth to make it the default. To revoke sp_dc, sign out
of open.spotify.com in your browser; to revoke OAuth, remove the app from your
Spotify account settings.`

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
	options := flags.New("auth")
	mode := options.String("mode", settings.AuthMode, "oauth or spdc")
	if err := options.Parse(args); err != nil {
		return fmt.Errorf("%w; see 'spotplay help auth'", err)
	}
	if options.NArg() != 0 {
		return errors.New("usage: spotplay auth [login [--mode oauth|spdc]|status|logout]")
	}
	switch *mode {
	case "spdc", "":
		return login(ctx, streams, settings)
	case "oauth":
		return oauthLogin(ctx, streams, settings)
	default:
		return errors.New("auth --mode must be oauth or spdc")
	}
}

func login(ctx context.Context, streams Streams, settings config.Settings) error {
	if settings.AuthMode == "oauth" {
		return oauthLogin(ctx, streams, settings)
	}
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
