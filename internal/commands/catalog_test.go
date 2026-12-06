package commands_test

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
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
		{[]string{"track", "info", catalogID, share + "track/" + catalogID + "?si=x", catalogTrack}, "GET", "/tracks", "tracks", url.Values{"ids": {catalogID + "," + catalogID + "," + catalogID}}, ""},
		{[]string{"artist", "top", share + "intl-de/artist/" + catalogID}, "GET", "/artists/" + catalogID + "/top-tracks", "tracks", nil, ""},
		{[]string{"artist", "top", catalogID}, "GET", "/artists/" + catalogID + "/top-tracks", "tracks", nil, ""},
		{[]string{"artist", "albums", "spotify:artist:" + catalogID}, "GET", "/artists/" + catalogID + "/albums", "page", url.Values{"include_groups": {"album,single,compilation"}, "limit": {"20"}, "offset": {"0"}}, ""},
		{[]string{"artist", "albums", "--limit=50", "--offset=20", share + "artist/" + catalogID}, "GET", "/artists/" + catalogID + "/albums", "page", url.Values{"include_groups": {"album,single,compilation"}, "limit": {"50"}, "offset": {"20"}}, ""},
		{[]string{"album", "tracks", catalogAlbum}, "GET", "/albums/" + catalogID + "/tracks", "page", url.Values{"limit": {"50"}, "offset": {"0"}}, ""},
		{[]string{"search", "--type", "podcast", "huberman"}, "GET", "/search", "search:shows", url.Values{"q": {"huberman"}, "type": {"show"}, "limit": {"5"}, "offset": {"0"}}, ""},
		{[]string{"show", "episodes", "spotify:show:" + catalogID}, "GET", "/shows/" + catalogID + "/episodes", "page", url.Values{"limit": {"20"}, "offset": {"0"}}, ""},
		{[]string{"podcast", "episodes", "--limit=50", "--offset=20", share + "show/" + catalogID + "?si=x"}, "GET", "/shows/" + catalogID + "/episodes", "page", url.Values{"limit": {"50"}, "offset": {"20"}}, ""},
		{[]string{"album", "tracks", "--limit=10", "--offset=50", share + "album/" + catalogID + "?si=x"}, "GET", "/albums/" + catalogID + "/tracks", "page", url.Values{"limit": {"10"}, "offset": {"50"}}, ""},
		{[]string{"library", "list"}, "GET", "/me/tracks", "page", url.Values{"limit": {"20"}, "offset": {"0"}}, ""},
		{[]string{"library", "list", "--type", "album", "--limit", "50", "--offset=3"}, "GET", "/me/albums", "page", url.Values{"limit": {"50"}, "offset": {"3"}}, ""},
		{[]string{"library", "save", catalogTrack, share + "album/" + catalogID + "?si=share"}, "PUT", "/me/library", "mutation", url.Values{"uris": {catalogTrack + "," + catalogAlbum}}, ""},
		{[]string{"library", "remove", catalogAlbum}, "DELETE", "/me/library", "mutation", url.Values{"uris": {catalogAlbum}}, ""},
		{[]string{"library", "contains", catalogAlbum, "spotify:artist:" + catalogID, catalogAlbum}, "GET", "/me/library/contains", "contains", url.Values{"uris": {catalogAlbum + ",spotify:artist:" + catalogID + "," + catalogAlbum}}, ""},
		{[]string{"playlist", "list", "--offset=100000", "--limit=1"}, "GET", "/me/playlists", "page", url.Values{"limit": {"1"}, "offset": {"100000"}}, ""},
		{[]string{"playlist", "items", "--limit=50", catalogPlaylistID, "--offset=1"}, "GET", items, "page", url.Values{"additional_types": {"track,episode"}, "limit": {"50"}, "offset": {"1"}}, ""},
		{[]string{"playlist", "create", "After Hours"}, "POST", "/me/playlists", "object", nil, `{"public":false,"name":"After Hours"}`},
		{[]string{"playlist", "create", "--description", "Sets from 2026", "--public", "After Hours"}, "POST", "/me/playlists", "object", nil, `{"name":"After Hours","public":true,"description":"Sets from 2026"}`},
		{[]string{"playlist", "add", share + "playlist/" + catalogPlaylistID + "?si=x", catalogTrack, share + "episode/" + catalogID, catalogTrack}, "POST", items, "mutation", nil, `{"uris":["` + catalogTrack + `","` + catalogEpisode + `","` + catalogTrack + `"]}`},
		{[]string{"playlist", "remove", "spotify:playlist:" + catalogPlaylistID, catalogEpisode, catalogTrack}, "DELETE", items, "mutation", nil, `{"items":[{"uri":"` + catalogEpisode + `"},{"uri":"` + catalogTrack + `"}]}`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r, err := testutil.BuildRequest(tc.args)
			require.NoError(t, err)
			assert.Equal(t, tc.method, r.Method)
			assert.Equal(t, tc.path, r.Path)
			assert.Equal(t, tc.view, r.View)
			assert.Equal(t, tc.query.Encode(), r.Query.Encode())
			if tc.body == "" {
				// Not assert.Nil: a typed nil body would still be sent as JSON null.
				assert.Equal(t, nil, r.Body)
				return
			}
			wire, err := json.Marshal(r.Body)
			require.NoError(t, err)
			assert.JSONEq(t, tc.body, string(wire))
		})
	}
}

func TestCatalogTypes(t *testing.T) {
	for _, kind := range []string{"track", "album", "artist", "playlist", "show", "episode", "audiobook"} {
		t.Run("search/"+kind, func(t *testing.T) {
			r, err := testutil.BuildRequest([]string{"search", "--type", kind, "test"})
			require.NoError(t, err)
			assert.Equal(t, "search:"+kind+"s", r.View)
			assert.Equal(t, kind, r.Query.Get("type"))
		})
	}
	for _, kind := range []string{"track", "album", "show", "episode", "audiobook"} {
		t.Run("library/list/"+kind, func(t *testing.T) {
			r, err := testutil.BuildRequest([]string{"library", "list", "--type", kind})
			require.NoError(t, err)
			assert.Equal(t, "/me/"+kind+"s", r.Path)
		})
	}
}

func TestCatalogRequestErrors(t *testing.T) {
	for _, tc := range []struct{ command, hint string }{
		{"", "expected"}, {"unknown", "unknown"}, {"library get", "unknown"}, {"playlist get", "unknown"},
		{"search", "terms"}, {"search --type track,album x", "--type"}, {"search --flag x", "flag"},
		{"search --limit x term", "limit"}, {"search --limit -1 term", "limit"}, {"search --limit 11 term", "limit"},
		{"search --offset=-1 x", "offset"}, {"search --offset 1001 x", "offset"},
		{"library list item", "unknown command"}, {"library list --type artist", "--type"},
		{"library list --limit=0", "limit"}, {"library list --limit=51", "limit"},
		{"library save", "URI"}, {"library contains " + catalogID, "item 1"},
		{"library remove " + catalogTrack + " spotify:artist:" + catalogID, "item 2"},
		{"library save --type track " + catalogTrack, "flag"},
		{"playlist list extra", "unknown command"}, {"playlist list --offset=100001", "offset"},
		{"playlist items", "accepts 1 arg"},
		{"playlist items " + catalogTrack, "playlist"}, {"playlist create", "name"},
		{"playlist create two words", "quote"}, {"playlist create --public=maybe name", "public"},
		{"playlist add " + catalogPlaylistID, "URI"}, {"playlist add " + catalogPlaylistID + " " + catalogAlbum, "item 1"},
		{"playlist remove " + catalogPlaylistID + " " + catalogID, "item 1"},
		{"track", "expected"}, {"track info", "expected 1 to 50"}, {"track info " + catalogAlbum, "track 1"},
		{"track info " + catalogID + " nope", "track 2"},
		{"artist", "expected"}, {"artist top", "accepts 1 arg"}, {"artist top " + catalogTrack, "artist ID"},
		{"artist albums", "accepts 1 arg"}, {"artist albums " + catalogAlbum, "artist ID"},
		{"artist albums --limit=51 " + catalogID, "limit"},
		{"album", "expected"}, {"album tracks", "accepts 1 arg"}, {"album tracks " + catalogTrack, "album ID"},
		{"album tracks --limit=0 " + catalogID, "limit"}, {"album tracks --offset=-1 " + catalogID, "offset"},
		{"show", "expected"}, {"show episodes", "accepts 1 arg"}, {"show episodes " + catalogEpisode, "expected a show ID"},
		{"podcast episodes --limit=51 " + catalogID, "limit"}, {"search --type podcasts x", "--type"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			r, err := testutil.BuildRequest(strings.Fields(tc.command))
			assert.ErrorContains(t, err, tc.hint, "request: %+v", r)
		})
	}
	for _, args := range [][]string{{"search", "  "}, {"playlist", "create", "  "}} {
		_, err := testutil.BuildRequest(args)
		assert.Error(t, err, "args: %q", args)
	}
}

func TestCatalogBatchLimits(t *testing.T) {
	for _, tc := range []struct {
		command string
		max     int
	}{
		{"library save", 40}, {"library remove", 40}, {"library contains", 40},
		{"playlist add " + catalogPlaylistID, 100}, {"playlist remove " + catalogPlaylistID, 100},
		{"track info", 50}, {"queue remove", 50},
	} {
		t.Run(tc.command, func(t *testing.T) {
			args := append(strings.Fields(tc.command), slices.Repeat([]string{catalogTrack}, tc.max)...)
			_, err := testutil.BuildRequest(args)
			require.NoError(t, err, "exactly %d items", tc.max)
			_, err = testutil.BuildRequest(append(args, catalogTrack))
			require.Error(t, err, "accepted %d items", tc.max+1)
		})
	}
}
