package commands

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type pageOptions struct {
	limit, offset                 int
	minLimit, maxLimit, maxOffset int // maxOffset is zero if the endpoint has no documented upper bound.
}

func (p *pageOptions) register(f *pflag.FlagSet) {
	f.IntVar(&p.limit, "limit", p.limit, fmt.Sprintf("number of results (%d–%d)", p.minLimit, p.maxLimit))
	f.IntVar(&p.offset, "offset", 0, "zero-based index of first result")
}

func (p pageOptions) query() (url.Values, error) {
	if p.limit < p.minLimit || p.limit > p.maxLimit {
		return nil, fmt.Errorf("--limit must be between %d and %d", p.minLimit, p.maxLimit)
	}
	if p.offset < 0 {
		return nil, fmt.Errorf("--offset cannot be negative")
	}
	if p.maxOffset > 0 && p.offset > p.maxOffset {
		return nil, fmt.Errorf("--offset cannot exceed %d", p.maxOffset)
	}
	return url.Values{"limit": {strconv.Itoa(p.limit)}, "offset": {strconv.Itoa(p.offset)}}, nil
}

func newSearchCommand(run requestRunner) *cobra.Command {
	const kinds = "track, album, artist, playlist, show (or podcast), episode, or audiobook"
	var kind string
	page := pageOptions{limit: 5, maxLimit: 10, maxOffset: 1000}
	cmd := requestCommand("search TERMS...", "Search Spotify's catalog", nil, run, func(args []string) (Request, error) {
		q, err := page.query()
		if err != nil {
			return Request{}, err
		}
		kind := kind
		switch kind {
		case "podcast":
			kind = "show" // Spotify's name for a podcast.
		case "track", "album", "artist", "playlist", "show", "episode", "audiobook":
		default:
			return Request{}, fmt.Errorf("invalid --type %q (choose %s)", kind, kinds)
		}
		terms := strings.TrimSpace(strings.Join(args, " "))
		if terms == "" {
			return Request{}, fmt.Errorf("expected one or more search terms")
		}
		q.Set("q", terms)
		q.Set("type", kind)
		return Request{Method: http.MethodGet, Path: "/search", Query: q, View: "search:" + kind + "s"}, nil
	})
	cmd.Flags().StringVar(&kind, "type", "track", "result type: "+kinds)
	page.register(cmd.Flags())
	return cmd
}

// MaxTrackLookups bounds one 'track info' call; each track is a request.
const MaxTrackLookups = 50

func newTrackCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("track", "Look up tracks")
	info := requestCommand("info TRACK...", "Show details and play counts for up to 50 tracks", nil, run, func(args []string) (Request, error) {
		if len(args) < 1 || len(args) > MaxTrackLookups {
			return Request{}, fmt.Errorf("expected 1 to %d tracks, got %d", MaxTrackLookups, len(args))
		}
		ids := make([]string, len(args))
		for i, arg := range args {
			uri, err := SpotifyURI(arg, "track", "track")
			if err != nil {
				return Request{}, fmt.Errorf("track %d: %w", i+1, err)
			}
			ids[i] = strings.TrimPrefix(uri, "spotify:track:")
		}
		q := url.Values{"ids": {strings.Join(ids, ",")}}
		return Request{Method: http.MethodGet, Path: "/tracks", Query: q, View: "tracks"}, nil
	})
	info.Long = "Show the name, artists, album, duration and cover art of up to 50 tracks, " +
		"in input order. Play counts need the cookie sign-in. TRACK accepts a Spotify URI, " +
		"open.spotify.com URL, or bare track ID. With --json, unknown tracks are null."
	cmd.AddCommand(info)
	return cmd
}

func newArtistCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("artist", "Look up artists")
	top := requestCommand("top ARTIST", "Show an artist's 10 popular tracks with play counts", cobra.ExactArgs(1), run, func(args []string) (Request, error) {
		uri, err := SpotifyURI(args[0], "artist", "artist")
		if err != nil {
			return Request{}, fmt.Errorf("expected an artist ID, URI, or URL: %w", err)
		}
		id := strings.TrimPrefix(uri, "spotify:artist:")
		return Request{Method: http.MethodGet, Path: "/artists/" + id + "/top-tracks", View: "tracks"}, nil
	})
	top.Long = "Show the 10 tracks of an artist page's Popular list with their play counts, plus " +
		"the artist's monthly listeners. Spotify's order weighs recent listening; sort by play " +
		"count for all-time favourites. Needs the cookie sign-in: Spotify no longer offers artist " +
		"top tracks to OAuth apps. ARTIST accepts a Spotify URI, open.spotify.com URL, or bare artist ID."
	page := pageOptions{limit: 20, minLimit: 1, maxLimit: 50}
	albums := requestCommand("albums ARTIST", "List an artist's albums, singles and compilations", cobra.ExactArgs(1), run, func(args []string) (Request, error) {
		q, err := page.query()
		if err != nil {
			return Request{}, err
		}
		id, err := catalogID(args[0], "artist")
		if err != nil {
			return Request{}, err
		}
		q.Set("include_groups", "album,single,compilation")
		return Request{Method: http.MethodGet, Path: "/artists/" + id + "/albums", Query: q, View: "page"}, nil
	})
	albums.Long = "List an artist's albums, then singles and compilations. With the cookie sign-in " +
		"this is the discography on the artist page, which may leave out older releases of prolific " +
		"artists. ARTIST accepts a Spotify URI, open.spotify.com URL, or bare artist ID."
	page.register(albums.Flags())
	cmd.AddCommand(top, albums)
	return cmd
}

func newAlbumCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("album", "Look up albums")
	page := pageOptions{limit: 50, minLimit: 1, maxLimit: 50}
	tracks := requestCommand("tracks ALBUM", "List an album's tracks", cobra.ExactArgs(1), run, func(args []string) (Request, error) {
		q, err := page.query()
		if err != nil {
			return Request{}, err
		}
		id, err := catalogID(args[0], "album")
		if err != nil {
			return Request{}, err
		}
		return Request{Method: http.MethodGet, Path: "/albums/" + id + "/tracks", Query: q, View: "page"}, nil
	})
	tracks.Long = "List an album's tracks in order. With the cookie sign-in they include play counts. " +
		"ALBUM accepts a Spotify URI, open.spotify.com URL, or bare album ID."
	page.register(tracks.Flags())
	cmd.AddCommand(tracks)
	return cmd
}

func newShowCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("show", "Look up podcasts")
	cmd.Aliases = []string{"podcast"}
	page := pageOptions{limit: 20, minLimit: 1, maxLimit: 50}
	episodes := requestCommand("episodes SHOW", "List a podcast's episodes, newest first", cobra.ExactArgs(1), run, func(args []string) (Request, error) {
		q, err := page.query()
		if err != nil {
			return Request{}, err
		}
		id, err := catalogID(args[0], "show")
		if err != nil {
			return Request{}, err
		}
		return Request{Method: http.MethodGet, Path: "/shows/" + id + "/episodes", Query: q, View: "page"}, nil
	})
	episodes.Long = "List a podcast's episodes, newest first, with their release dates. " +
		"SHOW accepts a Spotify URI, open.spotify.com URL, or bare show ID; find one with " +
		"'spotplay search --type podcast'."
	page.register(episodes.Flags())
	cmd.AddCommand(episodes)
	return cmd
}

// catalogID validates a URI, URL or bare ID of one kind and returns its ID.
func catalogID(raw, kind string) (string, error) {
	uri, err := SpotifyURI(raw, kind, kind)
	if err != nil {
		article := "a"
		if strings.ContainsRune("aeiou", rune(kind[0])) {
			article = "an"
		}
		return "", fmt.Errorf("expected %s %s ID, URI, or URL: %w", article, kind, err)
	}
	return strings.TrimPrefix(uri, "spotify:"+kind+":"), nil
}

func newLibraryCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("library", "List and manage saved items")
	const kinds = "track, album, show, episode, or audiobook"
	var kind string
	page := pageOptions{limit: 20, minLimit: 1, maxLimit: 50}
	list := requestCommand("list", "List saved items", cobra.NoArgs, run, func([]string) (Request, error) {
		q, err := page.query()
		if err != nil {
			return Request{}, err
		}
		switch kind {
		case "track", "album", "show", "episode", "audiobook":
		default:
			return Request{}, fmt.Errorf("invalid --type %q (choose %s)", kind, kinds)
		}
		return Request{Method: http.MethodGet, Path: "/me/" + kind + "s", Query: q, View: "page"}, nil
	})
	list.Flags().StringVar(&kind, "type", "track", "saved item type: "+kinds)
	page.register(list.Flags())
	cmd.AddCommand(list,
		libraryItemsCommand("save", "Save up to 40 items", http.MethodPut, run),
		libraryItemsCommand("remove", "Remove up to 40 saved items", http.MethodDelete, run),
		libraryItemsCommand("contains", "Check up to 40 items in input order", http.MethodGet, run),
	)
	return cmd
}

func libraryItemsCommand(name, short, method string, run requestRunner) *cobra.Command {
	return requestCommand(name+" URI...", short, nil, run, func(args []string) (Request, error) {
		allowed := []string{"track", "album", "episode", "show", "audiobook", "user", "playlist"}
		r := Request{Method: method, Path: "/me/library", View: "mutation"}
		if method == http.MethodGet {
			r.Path, r.View = "/me/library/contains", "contains"
			// Spotify lists artists for contains, but not for save or remove.
			allowed = append(allowed, "artist")
		}
		uris, err := catalogURIs(args, 40, allowed...)
		if err != nil {
			return Request{}, err
		}
		r.Query = url.Values{"uris": {strings.Join(uris, ",")}}
		return r, nil
	})
}

func newPlaylistCommand(run requestRunner) *cobra.Command {
	cmd := commandGroup("playlist", "List, create, and edit playlists")
	cmd.Long = "List, create, and edit playlists. PLAYLIST accepts an ID, Spotify URI, or open.spotify.com URL."
	playlists := pageOptions{limit: 20, minLimit: 1, maxLimit: 50, maxOffset: 100000}
	entries := pageOptions{limit: 20, minLimit: 1, maxLimit: 50}
	list := requestCommand("list", "List your playlists", cobra.NoArgs, run, func([]string) (Request, error) {
		q, err := playlists.query()
		return Request{Method: http.MethodGet, Path: "/me/playlists", Query: q, View: "page"}, err
	})
	playlists.register(list.Flags())
	items := requestCommand("items PLAYLIST", "List tracks and episodes in a playlist", cobra.ExactArgs(1), run, func(args []string) (Request, error) {
		q, err := entries.query()
		if err != nil {
			return Request{}, err
		}
		path, err := catalogPlaylistPath(args[0])
		if err != nil {
			return Request{}, err
		}
		q.Set("additional_types", "track,episode")
		return Request{Method: http.MethodGet, Path: path, Query: q, View: "page"}, nil
	})
	entries.register(items.Flags())
	cmd.AddCommand(list, items, newPlaylistCreateCommand(run),
		playlistEditCommand("add", "Add up to 100 tracks or episodes", http.MethodPost, run),
		playlistEditCommand("remove", "Remove up to 100 tracks or episodes", http.MethodDelete, run),
	)
	return cmd
}

func newPlaylistCreateCommand(run requestRunner) *cobra.Command {
	var public bool
	var description string
	cmd := requestCommand("create NAME", "Create a playlist (private by default)", nil, run, func(args []string) (Request, error) {
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return Request{}, fmt.Errorf("expected one nonempty name (quote names containing spaces)")
		}
		body := map[string]any{"name": args[0], "public": public}
		if description != "" {
			body["description"] = description
		}
		return Request{Method: http.MethodPost, Path: "/me/playlists", Body: body, View: "object"}, nil
	})
	cmd.Flags().BoolVar(&public, "public", false, "create a public playlist")
	cmd.Flags().StringVar(&description, "description", "", "playlist description")
	return cmd
}

func playlistEditCommand(name, short, method string, run requestRunner) *cobra.Command {
	return requestCommand(name+" PLAYLIST URI...", short, nil, run, func(args []string) (Request, error) {
		if len(args) < 2 {
			return Request{}, fmt.Errorf("expected PLAYLIST followed by track or episode URIs")
		}
		path, err := catalogPlaylistPath(args[0])
		if err != nil {
			return Request{}, err
		}
		uris, err := catalogURIs(args[1:], 100, "track", "episode")
		if err != nil {
			return Request{}, err
		}
		r := Request{Method: method, Path: path, View: "mutation"}
		if method == http.MethodPost {
			r.Body = map[string]any{"uris": uris}
		} else {
			items := make([]map[string]string, len(uris))
			for i, uri := range uris {
				items[i] = map[string]string{"uri": uri}
			}
			r.Body = map[string]any{"items": items}
		}
		return r, nil
	})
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
