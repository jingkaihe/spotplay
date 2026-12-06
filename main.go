package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
)

const usage = `spotplay — control Spotify from the terminal

Usage: spotplay [--json] COMMAND [options] [arguments]

Start here: spotplay auth     (sign in with Chrome in a dedicated profile)
Then:       spotplay devices

`

const authHelp = `Authentication:
  auth                                  Sign in with cookies (default: Chrome)
  auth --mode cookies --browser chrome  Same as above; also supports chromium
  auth --mode oauth                     Sign in using OAuth with PKCE
  auth logout                           Delete local spotplay credentials and profile

Cookie sign-in uses a private spotplay browser profile, never your regular one.
To bring your own sp_dc instead, set SPOTPLAY_COOKIE_FILE or SPOTPLAY_SP_DC.
To use OAuth instead:
  1. Create a Web API app at https://developer.spotify.com/dashboard.
  2. Register this exact redirect URI: http://127.0.0.1:43821/callback
  3. Unset SPOTPLAY_SP_DC, SPOTPLAY_COOKIE_FILE and SPOTPLAY_ACCESS_TOKEN.
  4. Run SPOTPLAY_CLIENT_ID=YOUR_CLIENT_ID spotplay auth --mode oauth and open the
     printed Spotify URL on this computer. No client secret is needed.
SPOTPLAY_ACCESS_TOKEN can also supply a pre-authorized OAuth bearer token.`

type request struct {
	Method, Path, View string
	Query              url.Values
	Body               any
}

func help(w io.Writer, command string) error {
	switch command {
	case "":
		fmt.Fprintln(w, usage+playerHelp+"\n\n"+catalogHelp+"\n\n"+authHelp)
	case "auth":
		fmt.Fprintln(w, authHelp)
	case "library", "search", "playlist":
		fmt.Fprintln(w, catalogHelp)
	case "queue", "status", "devices", "transfer", "play", "pause", "next", "previous", "volume", "seek", "repeat", "shuffle":
		fmt.Fprintln(w, playerHelp)
	default:
		return fmt.Errorf("unknown command %q; run 'spotplay help'", command)
	}
	return nil
}

func run(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("spotplay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonMode := fs.Bool("json", false, "print the original Spotify JSON response")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return help(out, "")
		}
		return err
	}
	args = fs.Args()
	if len(args) == 0 {
		return help(out, "")
	}
	if args[0] == "help" {
		if len(args) == 1 {
			return help(out, "")
		}
		return help(out, args[1])
	}
	if len(args) >= 2 && (args[1] == "--help" || args[1] == "-h" || (args[0] == "auth" && args[1] == "help")) {
		return help(out, args[0])
	}
	if args[0] == "auth" {
		err := authRun(ctx, args[1:], out)
		if errors.Is(err, flag.ErrHelp) {
			return help(out, "auth")
		}
		return err
	}
	var r request
	var err error
	switch args[0] {
	case "search", "library", "playlist":
		r, err = catalogRequest(args)
	case "queue", "status", "devices", "transfer", "play", "pause", "next", "previous", "volume", "seek", "repeat", "shuffle":
		r, err = playerRequest(args)
	default:
		return fmt.Errorf("unknown command %q; run 'spotplay help'", args[0])
	}
	if errors.Is(err, flag.ErrHelp) {
		return help(out, args[0])
	}
	if err != nil {
		return err
	}
	token, err := accessToken(ctx)
	if err != nil {
		return err
	}
	data, err := callAPI(ctx, spotifyHTTP(), "https://api.spotify.com/v1", token, r)
	if err != nil {
		return err
	}
	return render(out, r, data, *jsonMode)
}

var contentID = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
var userID = regexp.MustCompile(`^[[:alnum:]_.-]{1,128}$`)
var localePart = regexp.MustCompile(`^intl-[A-Za-z-]+$`)

// spotifyURI accepts share links (including locale prefixes), URIs and typed IDs.
// It never follows user-supplied links or inserts unvalidated text into paths.
func spotifyURI(raw, defaultKind string, allowed ...string) (string, error) {
	raw = strings.TrimSpace(raw)
	kind, id := defaultKind, raw
	switch {
	case strings.HasPrefix(raw, "spotify:"):
		parts := strings.Split(raw, ":")
		if len(parts) != 3 {
			return "", errors.New("expected spotify:TYPE:ID")
		}
		kind, id = parts[1], parts[2]
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host != "open.spotify.com" || u.User != nil {
			return "", errors.New("expected an https://open.spotify.com share link")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 3 && localePart.MatchString(parts[0]) {
			parts = parts[1:]
		}
		if len(parts) != 2 {
			return "", errors.New("expected a Spotify link containing TYPE/ID")
		}
		kind, id = parts[0], parts[1]
	}
	if !slices.Contains(allowed, kind) {
		return "", fmt.Errorf("expected a Spotify URI or URL of type %s", strings.Join(allowed, ", "))
	}
	if kind == "user" {
		if !userID.MatchString(id) {
			return "", errors.New("invalid Spotify user ID")
		}
	} else if !contentID.MatchString(id) {
		return "", errors.New("expected a 22-character Spotify content ID")
	}
	return "spotify:" + kind + ":" + id, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "spotplay:", oneLine(err.Error()))
		os.Exit(1)
	}
}
