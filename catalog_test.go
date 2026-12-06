package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	catalogID         = "4uLU6hMCjMI75M1A2tKUQC"
	catalogTrack      = "spotify:track:" + catalogID
	catalogAlbum      = "spotify:album:" + catalogID
	catalogEpisode    = "spotify:episode:" + catalogID
	catalogPlaylistID = "37i9dQZF1DXcBWIGoYBM5M"
)

func TestCatalogRequest(t *testing.T) {
	const items = "/playlists/" + catalogPlaylistID + "/items"
	const share = "https://open.spotify.com/"
	for _, tc := range []struct {
		args               []string
		method, path, view string
		query              url.Values
		body               string // Empty means no HTTP body; otherwise compare JSON values.
	}{
		{[]string{"search", "Earth,", "Wind", "&", "Fire"}, "GET", "/search", "search:tracks", url.Values{"q": {"Earth, Wind & Fire"}, "type": {"track"}, "limit": {"5"}, "offset": {"0"}}, ""},
		{[]string{"search", "--limit=10", "--offset", "1000", "--type", "artist", "artist:Miles Davis"}, "GET", "/search", "search:artists", url.Values{"q": {"artist:Miles Davis"}, "type": {"artist"}, "limit": {"10"}, "offset": {"1000"}}, ""},
		{[]string{"search", "--", "--type"}, "GET", "/search", "search:tracks", url.Values{"q": {"--type"}, "type": {"track"}, "limit": {"5"}, "offset": {"0"}}, ""},
		{[]string{"library", "list"}, "GET", "/me/tracks", "page", url.Values{"limit": {"20"}, "offset": {"0"}}, ""},
		{[]string{"library", "list", "--type", "album", "--limit", "50", "--offset=3"}, "GET", "/me/albums", "page", url.Values{"limit": {"50"}, "offset": {"3"}}, ""},
		{[]string{"library", "save", catalogTrack, share + "album/" + catalogID + "?si=share"}, "PUT", "/me/library", "mutation", url.Values{"uris": {catalogTrack + "," + catalogAlbum}}, ""},
		{[]string{"library", "remove", catalogAlbum}, "DELETE", "/me/library", "mutation", url.Values{"uris": {catalogAlbum}}, ""},
		{[]string{"library", "contains", catalogAlbum, "spotify:artist:" + catalogID, catalogAlbum}, "GET", "/me/library/contains", "contains", url.Values{"uris": {catalogAlbum + ",spotify:artist:" + catalogID + "," + catalogAlbum}}, ""},
		{[]string{"playlist", "list", "--offset=100000", "--limit=1"}, "GET", "/me/playlists", "page", url.Values{"limit": {"1"}, "offset": {"100000"}}, ""},
		{[]string{"playlist", "items", "--limit=50", "--offset=1", catalogPlaylistID}, "GET", items, "page", url.Values{"additional_types": {"track,episode"}, "limit": {"50"}, "offset": {"1"}}, ""},
		{[]string{"playlist", "create", "After Hours"}, "POST", "/me/playlists", "object", nil, `{"public":false,"name":"After Hours"}`},
		{[]string{"playlist", "create", "--description", "Sets from 2026", "--public", "After Hours"}, "POST", "/me/playlists", "object", nil, `{"name":"After Hours","public":true,"description":"Sets from 2026"}`},
		{[]string{"playlist", "add", share + "playlist/" + catalogPlaylistID + "?si=x", catalogTrack, share + "episode/" + catalogID, catalogTrack}, "POST", items, "mutation", nil, `{"uris":["` + catalogTrack + `","` + catalogEpisode + `","` + catalogTrack + `"]}`},
		{[]string{"playlist", "remove", "spotify:playlist:" + catalogPlaylistID, catalogEpisode, catalogTrack}, "DELETE", items, "mutation", nil, `{"items":[{"uri":"` + catalogEpisode + `"},{"uri":"` + catalogTrack + `"}]}`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r, err := catalogRequest(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if r.Method != tc.method || r.Path != tc.path || r.View != tc.view {
				t.Errorf("got %s %s (%s), want %s %s (%s)", r.Method, r.Path, r.View, tc.method, tc.path, tc.view)
			}
			if got, want := r.Query.Encode(), tc.query.Encode(); got != want {
				t.Errorf("query = %q, want %q", got, want)
			}
			if tc.body == "" {
				if r.Body != nil {
					t.Errorf("unexpected body: %#v", r.Body)
				}
				return
			}
			wire, err := json.Marshal(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if err := json.Unmarshal(wire, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.body), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("body = %s, want %s", wire, tc.body)
			}
		})
	}
}

func TestCatalogTypes(t *testing.T) {
	for _, kind := range []string{"track", "album", "artist", "playlist", "show", "episode", "audiobook"} {
		t.Run("search/"+kind, func(t *testing.T) {
			r, err := catalogRequest([]string{"search", "--type", kind, "test"})
			if err != nil || r.View != "search:"+kind+"s" || r.Query.Get("type") != kind {
				t.Fatalf("got %+v, %v", r, err)
			}
		})
	}
	for _, kind := range []string{"track", "album", "show", "episode", "audiobook"} {
		t.Run("library/list/"+kind, func(t *testing.T) {
			r, err := catalogRequest([]string{"library", "list", "--type", kind})
			if err != nil || r.Path != "/me/"+kind+"s" {
				t.Fatalf("got %+v, %v", r, err)
			}
		})
	}
}

func TestCatalogRequestErrors(t *testing.T) {
	for _, tc := range []struct{ command, hint string }{
		{"", "expected"}, {"unknown", "unknown"}, {"library", "list"}, {"library get", "unknown"},
		{"playlist", "list"}, {"playlist get", "unknown"},
		{"search", "terms"}, {"search --type track,album x", "--type"}, {"search --flag x", "flag"},
		{"search --limit x term", "limit"}, {"search --limit -1 term", "limit"}, {"search --limit 11 term", "limit"},
		{"search --offset=-1 x", "offset"}, {"search --offset 1001 x", "offset"},
		{"library list item", "unexpected"}, {"library list --type artist", "--type"},
		{"library list --limit=0", "limit"}, {"library list --limit=51", "limit"},
		{"library save", "URI"}, {"library contains " + catalogID, "item 1"},
		{"library remove " + catalogTrack + " spotify:artist:" + catalogID, "item 2"},
		{"library save --type track " + catalogTrack, "flag"},
		{"playlist list extra", "unexpected"}, {"playlist list --offset=100001", "offset"},
		{"playlist items", "playlist"}, {"playlist items " + catalogPlaylistID + " --limit 3", "flags"},
		{"playlist items " + catalogTrack, "playlist"}, {"playlist create", "name"},
		{"playlist create two words", "quote"}, {"playlist create --public=maybe name", "public"},
		{"playlist add " + catalogPlaylistID, "URI"}, {"playlist add " + catalogPlaylistID + " " + catalogAlbum, "item 1"},
		{"playlist remove " + catalogPlaylistID + " " + catalogID, "item 1"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			r, err := catalogRequest(strings.Fields(tc.command))
			if err == nil || !strings.Contains(err.Error(), tc.hint) {
				t.Fatalf("got %+v, %v; want error mentioning %q", r, err, tc.hint)
			}
		})
	}
	for _, args := range [][]string{{"search", "  "}, {"playlist", "create", "  "}} {
		if _, err := catalogRequest(args); err == nil {
			t.Errorf("expected error for %q", args)
		}
	}
}

func TestCatalogBatchLimits(t *testing.T) {
	for _, tc := range []struct {
		command string
		max     int
	}{
		{"library save", 40}, {"library remove", 40}, {"library contains", 40},
		{"playlist add " + catalogPlaylistID, 100}, {"playlist remove " + catalogPlaylistID, 100},
	} {
		t.Run(tc.command, func(t *testing.T) {
			args := append(strings.Fields(tc.command), slices.Repeat([]string{catalogTrack}, tc.max)...)
			if _, err := catalogRequest(args); err != nil {
				t.Fatalf("exactly %d items: %v", tc.max, err)
			}
			if _, err := catalogRequest(append(args, catalogTrack)); err == nil {
				t.Fatalf("accepted %d items", tc.max+1)
			}
		})
	}
}

func TestCatalogHelpFlag(t *testing.T) {
	for _, cmd := range []string{"search", "library list", "library save", "library remove", "library contains", "playlist list", "playlist items", "playlist create", "playlist add", "playlist remove"} {
		t.Run(cmd, func(t *testing.T) {
			if _, err := catalogRequest(append(strings.Fields(cmd), "--help")); !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("got %v, want flag.ErrHelp", err)
			}
			if !strings.Contains(catalogHelp, cmd+" ") {
				t.Errorf("no usage for %q", cmd)
			}
		})
	}
}
