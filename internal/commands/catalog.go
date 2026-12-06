package commands

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/pflag"
	"spotplay/internal/flags"
)

// CatalogHelp describes the catalog, library, and playlist commands.
const CatalogHelp = `Catalog, library, and playlists:
  search [--type TYPE] [--limit N] [--offset N] TERMS...
      TYPE: track (default), album, artist, playlist, show, episode, audiobook
  library list [--type TYPE] [--limit N] [--offset N]
      TYPE: track (default), album, show, episode, audiobook
  library save URI...       Save up to 40 items to your library
  library remove URI...     Remove up to 40 items from your library
  library contains URI...   Check up to 40 items, in input order
  playlist list [--limit N] [--offset N]
  playlist items [--limit N] [--offset N] PLAYLIST
  playlist create [--public] [--description TEXT] NAME
  playlist add PLAYLIST URI...
  playlist remove PLAYLIST URI...

  Put flags before positional arguments. Quote a playlist name containing spaces.
  PLAYLIST accepts an ID, Spotify URI, or open.spotify.com URL. For URI arguments,
  use typed Spotify URIs or open.spotify.com URLs. Playlist edits accept up to 100
  tracks or episodes. New playlists are private unless --public is given.`

// Catalog builds a search, library, or playlist request from command-line arguments.
func Catalog(args []string) (Request, error) {
	if len(args) == 0 {
		return Request{}, fmt.Errorf("expected search, library, or playlist")
	}
	switch args[0] {
	case "search":
		return catalogSearch(args[1:])
	case "library":
		if len(args) < 2 {
			return Request{}, fmt.Errorf("library: expected list, save, remove, or contains")
		}
		return catalogLibrary(args[1], args[2:])
	case "playlist":
		if len(args) < 2 {
			return Request{}, fmt.Errorf("playlist: expected list, items, create, add, or remove")
		}
		return catalogPlaylist(args[1], args[2:])
	default:
		return Request{}, fmt.Errorf("unknown catalog command %q (expected search, library, or playlist)", args[0])
	}
}

func catalogParse(f *pflag.FlagSet, args []string) error {
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", f.Name(), err)
	}
	return nil
}

// maxOffset is zero for endpoints without a documented upper bound.
func catalogPage(f *pflag.FlagSet, args []string, defaultLimit, minLimit, maxLimit, maxOffset int) (url.Values, error) {
	limit := f.Int("limit", defaultLimit, "number of results")
	offset := f.Int("offset", 0, "zero-based index of first result")
	if err := catalogParse(f, args); err != nil {
		return nil, err
	}
	if *limit < minLimit || *limit > maxLimit {
		return nil, fmt.Errorf("%s: --limit must be between %d and %d", f.Name(), minLimit, maxLimit)
	}
	if *offset < 0 {
		return nil, fmt.Errorf("%s: --offset cannot be negative", f.Name())
	}
	if maxOffset > 0 && *offset > maxOffset {
		return nil, fmt.Errorf("%s: --offset cannot exceed %d", f.Name(), maxOffset)
	}
	return url.Values{"limit": {strconv.Itoa(*limit)}, "offset": {strconv.Itoa(*offset)}}, nil
}

func catalogSearch(args []string) (Request, error) {
	f := flags.New("search")
	kind := f.String("type", "track", "result type")
	q, err := catalogPage(f, args, 5, 0, 10, 1000)
	if err != nil {
		return Request{}, err
	}
	switch *kind {
	case "track", "album", "artist", "playlist", "show", "episode", "audiobook":
	default:
		return Request{}, fmt.Errorf("search: invalid --type %q (choose track, album, artist, playlist, show, episode, or audiobook)", *kind)
	}
	terms := strings.TrimSpace(strings.Join(f.Args(), " "))
	if terms == "" {
		return Request{}, fmt.Errorf("search: expected one or more search terms")
	}
	q.Set("q", terms)
	q.Set("type", *kind)
	return Request{Method: http.MethodGet, Path: "/search", Query: q, View: "search:" + *kind + "s"}, nil
}

func catalogLibrary(sub string, args []string) (Request, error) {
	f := flags.New("library " + sub)
	switch sub {
	case "list":
		kind := f.String("type", "track", "saved item type")
		q, err := catalogPage(f, args, 20, 1, 50, 0)
		if err != nil {
			return Request{}, err
		}
		if f.NArg() != 0 {
			return Request{}, fmt.Errorf("library list: unexpected argument %q", f.Arg(0))
		}
		switch *kind {
		case "track", "album", "show", "episode", "audiobook":
		default:
			return Request{}, fmt.Errorf("library list: invalid --type %q (choose track, album, show, episode, or audiobook)", *kind)
		}
		return Request{Method: http.MethodGet, Path: "/me/" + *kind + "s", Query: q, View: "page"}, nil
	case "save", "remove", "contains":
		if err := catalogParse(f, args); err != nil {
			return Request{}, err
		}
		allowed := []string{"track", "album", "episode", "show", "audiobook", "user", "playlist"}
		r := Request{Method: http.MethodPut, Path: "/me/library", View: "mutation"}
		switch sub {
		case "remove":
			r.Method = http.MethodDelete
		case "contains":
			r = Request{Method: http.MethodGet, Path: "/me/library/contains", View: "contains"}
			// Spotify lists artists for contains, but not for save or remove.
			allowed = append(allowed, "artist")
		}
		uris, err := catalogURIs(f.Args(), 40, allowed...)
		if err != nil {
			return Request{}, fmt.Errorf("%s: %w", f.Name(), err)
		}
		r.Query = url.Values{"uris": {strings.Join(uris, ",")}}
		return r, nil
	default:
		return Request{}, fmt.Errorf("unknown library command %q (expected list, save, remove, or contains)", sub)
	}
}

func catalogURIs(raw []string, max int, allowed ...string) ([]string, error) {
	if len(raw) < 1 || len(raw) > max {
		return nil, fmt.Errorf("expected 1 to %d item URIs, got %d", max, len(raw))
	}
	uris := make([]string, len(raw))
	for i, arg := range raw {
		uri, err := SpotifyURI(arg, "", allowed...)
		if err != nil {
			return nil, fmt.Errorf("item %d (use a typed Spotify URI or URL): %w", i+1, err)
		}
		uris[i] = uri
	}
	return uris, nil
}

func catalogPlaylistPath(raw string) (string, error) {
	uri, err := SpotifyURI(raw, "playlist", "playlist")
	if err != nil {
		return "", fmt.Errorf("expected a playlist ID, URI, or URL: %w", err)
	}
	return "/playlists/" + url.PathEscape(strings.TrimPrefix(uri, "spotify:playlist:")) + "/items", nil
}

func catalogPlaylist(sub string, args []string) (Request, error) {
	f := flags.New("playlist " + sub)
	switch sub {
	case "list":
		q, err := catalogPage(f, args, 20, 1, 50, 100000)
		if err != nil {
			return Request{}, err
		}
		if f.NArg() != 0 {
			return Request{}, fmt.Errorf("playlist list: unexpected argument %q", f.Arg(0))
		}
		return Request{Method: http.MethodGet, Path: "/me/playlists", Query: q, View: "page"}, nil
	case "items":
		q, err := catalogPage(f, args, 20, 1, 50, 0)
		if err != nil {
			return Request{}, err
		}
		if f.NArg() != 1 {
			return Request{}, fmt.Errorf("playlist items: expected one playlist after any flags")
		}
		path, err := catalogPlaylistPath(f.Arg(0))
		if err != nil {
			return Request{}, err
		}
		q.Set("additional_types", "track,episode")
		return Request{Method: http.MethodGet, Path: path, Query: q, View: "page"}, nil
	case "create":
		public := f.Bool("public", false, "create a public playlist")
		description := f.String("description", "", "playlist description")
		if err := catalogParse(f, args); err != nil {
			return Request{}, err
		}
		if f.NArg() != 1 || strings.TrimSpace(f.Arg(0)) == "" {
			return Request{}, fmt.Errorf("playlist create: expected one nonempty name after any flags (quote names containing spaces)")
		}
		body := map[string]any{"name": f.Arg(0), "public": *public}
		if *description != "" {
			body["description"] = *description
		}
		return Request{Method: http.MethodPost, Path: "/me/playlists", Body: body, View: "object"}, nil
	case "add", "remove":
		if err := catalogParse(f, args); err != nil {
			return Request{}, err
		}
		if f.NArg() < 2 {
			return Request{}, fmt.Errorf("%s: expected PLAYLIST followed by track or episode URIs", f.Name())
		}
		path, err := catalogPlaylistPath(f.Arg(0))
		if err != nil {
			return Request{}, err
		}
		uris, err := catalogURIs(f.Args()[1:], 100, "track", "episode")
		if err != nil {
			return Request{}, fmt.Errorf("%s: %w", f.Name(), err)
		}
		if sub == "add" {
			return Request{Method: http.MethodPost, Path: path, Body: map[string]any{"uris": uris}, View: "mutation"}, nil
		}
		items := make([]map[string]string, len(uris))
		for i, uri := range uris {
			items[i] = map[string]string{"uri": uri}
		}
		return Request{Method: http.MethodDelete, Path: path, Body: map[string]any{"items": items}, View: "mutation"}, nil
	default:
		return Request{}, fmt.Errorf("unknown playlist command %q (expected list, items, create, add, or remove)", sub)
	}
}
