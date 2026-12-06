package spotify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func catalogRequest(t *testing.T, args ...string) commands.Request {
	t.Helper()
	r, err := testutil.BuildRequest(args)
	require.NoError(t, err)
	return r
}

// getAlbumFixture is the shape of a live getAlbum reply, trimmed.
const getAlbumFixture = `{"data": {"albumUnion": {
  "__typename": "Album",
  "uri": "spotify:album:4aawyAB9vmqN3uQ7FjRGTy",
  "name": "Record",
  "artists": {"items": [{"uri": "spotify:artist:band", "profile": {"name": "Band"}}]},
  "coverArt": {"sources": [
    {"url": "https://i.scdn.co/image/small", "width": 64, "height": 64},
    {"url": "https://i.scdn.co/image/large", "width": 640, "height": 640}
  ]},
  "tracksV2": {"totalCount": 3, "items": [
    {"uid": "u1", "track": {
      "uri": "spotify:track:3n3Ppam7vgaVa1iaRUc9Lp", "name": "Opening",
      "artists": {"items": [{"uri": "spotify:artist:band", "profile": {"name": "Band"}}]},
      "duration": {"totalMilliseconds": 193813}, "playcount": "521824596",
      "contentRating": {"label": "NONE"}, "playability": {"playable": true}
    }},
    {"uid": "u2", "track": {
      "uri": "spotify:track:0DiWol3AO6WpXZgp0goxAV", "name": "Second",
      "artists": {"items": [{"uri": "spotify:artist:band", "profile": {"name": "Band"}}]},
      "duration": {"totalMilliseconds": 1000}
    }}
  ]}
}}}`

func TestCatalogAlbumTracks(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, vars := pfOperation(t, r)
		assert.Equal(t, "getAlbum", op)
		assert.Equal(t, map[string]any{"uri": fixtureAlbumURI, "locale": "", "offset": 0.0, "limit": 2.0}, vars)
		fmt.Fprint(w, getAlbumFixture)
	})
	r := catalogRequest(t, "album", "tracks", "--limit=2", fixtureAlbumURI)
	data, err := callCatalog(t.Context(), client, "fixture-token", r)
	require.NoError(t, err)
	var page struct {
		Items []objectMap `json:"items"`
		Total float64     `json:"total"`
		Next  bool        `json:"next"`
	}
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Items, 2)
	assert.Equal(t, 3.0, page.Total)
	assert.True(t, page.Next)
	first := page.Items[0]
	assert.Equal(t, "Opening", first["name"])
	assert.Equal(t, 193813.0, first["duration_ms"])
	assert.Equal(t, 521824596.0, first["playcount"])
	album := object(first["album"])
	assert.Equal(t, "Record", album["name"])
	assert.Equal(t, fixtureAlbumURI, album["uri"])
	assert.Equal(t, "https://i.scdn.co/image/large", object(array(album["images"])[0])["url"], "largest first")

	var out bytes.Buffer
	require.NoError(t, Render(&out, r, data, false))
	assert.Contains(t, out.String(), "Opening")
	assert.Contains(t, out.String(), "Next page: --offset 2")
}

func TestCatalogAlbumTracksErrors(t *testing.T) {
	reply := `{"data": {"albumUnion": {"__typename": "NotFound"}}}`
	client := pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, reply)
	})
	_, err := callCatalog(t.Context(), client, "fixture-token", catalogRequest(t, "album", "tracks", fixtureAlbumURI))
	assert.EqualError(t, err, "album not found")
}

func TestCatalogArtistAlbums(t *testing.T) {
	release := func(id, name, kind string, year int) string {
		return fmt.Sprintf(`{"releases": {"items": [{
			"uri": "spotify:album:%s", "name": %q, "type": %q,
			"date": {"year": %d, "month": 3, "day": 6, "precision": "DAY"},
			"tracks": {"totalCount": 12},
			"coverArt": {"sources": [{"url": "https://i.scdn.co/image/%s", "width": 640, "height": 640}]}
		}]}}`, id, name, kind, year, id)
	}
	overview := `{"data": {"artistUnion": {
		"__typename": "Artist", "uri": "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi",
		"profile": {"name": "Band"},
		"discography": {
			"albums": {"totalCount": 2, "items": [` + release("aaaaaaaaaaaaaaaaaaaaaa", "Second LP", "ALBUM", 2026) + "," +
		release("bbbbbbbbbbbbbbbbbbbbbb", "First LP", "ALBUM", 2020) + `]},
			"singles": {"totalCount": 1, "items": [` + release("cccccccccccccccccccccc", "Single", "SINGLE", 2025) + `]},
			"compilations": {"totalCount": 1, "items": [{"releases": {"items": []}}]}
		}
	}}}`
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, _ := pfOperation(t, r)
		assert.Equal(t, "queryArtistOverview", op)
		fmt.Fprint(w, overview)
	})
	r := catalogRequest(t, "artist", "albums", "--limit=2", "4tZwfgrHOc3mvqYlEYSvVi")
	data, err := callCatalog(t.Context(), client, "fixture-token", r)
	require.NoError(t, err)
	assert.JSONEq(t, `{"total": 3, "next": true, "items": [
		{"uri": "spotify:album:aaaaaaaaaaaaaaaaaaaaaa", "id": "aaaaaaaaaaaaaaaaaaaaaa", "type": "album",
		 "name": "Second LP", "album_type": "album", "release_date": "2026-03-06", "total_tracks": 12,
		 "artists": [{"uri": "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi", "id": "4tZwfgrHOc3mvqYlEYSvVi", "type": "artist", "name": "Band"}],
		 "images": [{"url": "https://i.scdn.co/image/aaaaaaaaaaaaaaaaaaaaaa", "width": 640, "height": 640}]},
		{"uri": "spotify:album:bbbbbbbbbbbbbbbbbbbbbb", "id": "bbbbbbbbbbbbbbbbbbbbbb", "type": "album",
		 "name": "First LP", "album_type": "album", "release_date": "2020-03-06", "total_tracks": 12,
		 "artists": [{"uri": "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi", "id": "4tZwfgrHOc3mvqYlEYSvVi", "type": "artist", "name": "Band"}],
		 "images": [{"url": "https://i.scdn.co/image/bbbbbbbbbbbbbbbbbbbbbb", "width": 640, "height": 640}]}
	]}`, string(data))

	data, err = callCatalog(t.Context(), client, "fixture-token",
		catalogRequest(t, "artist", "albums", "--offset=2", "4tZwfgrHOc3mvqYlEYSvVi"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "Single")
	assert.NotContains(t, string(data), `"next"`)

	data, err = callCatalog(t.Context(), client, "fixture-token",
		catalogRequest(t, "artist", "albums", "--offset=9", "4tZwfgrHOc3mvqYlEYSvVi"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"items": [], "total": 3}`, string(data))
}

const showURI = "spotify:show:79CkJF3UJTHFV8Dse3Oy0P"

// podcastEpisodesFixture is the shape of a live queryPodcastEpisodes reply, trimmed.
const podcastEpisodesFixture = `{"data": {"podcastUnionV2": {
  "__typename": "Podcast", "uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P", "name": "Huberman Lab",
  "episodesV2": {"totalCount": 464, "items": [
    {"uid": "u1", "entity": {"data": {
      "__typename": "Episode", "uri": "spotify:episode:5yGbbE0ISfTXNEJqwbLB9j", "name": "Essentials: Fitness",
      "duration": {"totalMilliseconds": 2236437}, "releaseDate": {"isoString": "2026-12-03T09:00:00Z"},
      "contentRating": {"label": "NONE"},
      "coverArt": {"sources": [{"url": "https://i.scdn.co/image/episode", "width": 640, "height": 640}]},
      "podcastV2": {"data": {"__typename": "Podcast", "uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P",
        "name": "Huberman Lab", "publisher": {"name": "Scicomm Media"}}}
    }}},
    {"uid": "u2", "entity": {"data": {
      "__typename": "Episode", "uri": "spotify:episode:4JIM6biMG5CQDsSMQFwG3O", "name": "Master Your Sleep",
      "duration": {"totalMilliseconds": 4756767}
    }}}
  ]}
}}}`

func TestCatalogShowEpisodes(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, vars := pfOperation(t, r)
		assert.Equal(t, "queryPodcastEpisodes", op)
		assert.Equal(t, map[string]any{
			"uri": showURI, "offset": 20.0, "limit": 2.0, "includeEpisodeContentRatingsV2": false,
		}, vars)
		fmt.Fprint(w, podcastEpisodesFixture)
	})
	r := catalogRequest(t, "podcast", "episodes", "--limit=2", "--offset=20", showURI)
	data, err := callCatalog(t.Context(), client, "fixture-token", r)
	require.NoError(t, err)
	var page struct {
		Items []objectMap `json:"items"`
		Total float64     `json:"total"`
		Next  bool        `json:"next"`
	}
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Items, 2)
	assert.Equal(t, 464.0, page.Total)
	assert.True(t, page.Next)
	first := page.Items[0]
	assert.Equal(t, "episode", first["type"])
	assert.Equal(t, "2026-12-03", first["release_date"])
	assert.Equal(t, 2236437.0, first["duration_ms"])
	assert.Equal(t, "Scicomm Media", object(first["show"])["publisher"])
	// Episodes without their own podcast details get the podcast's.
	assert.Equal(t, map[string]any{
		"uri": showURI, "id": "79CkJF3UJTHFV8Dse3Oy0P", "type": "show", "name": "Huberman Lab",
	}, page.Items[1]["show"])

	var out bytes.Buffer
	require.NoError(t, Render(&out, r, data, false))
	assert.Regexp(t, "Master Your Sleep +Huberman Lab +spotify:episode:4JIM6biMG5CQDsSMQFwG3O", out.String())
}

func TestCatalogShowEpisodesNotFound(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data": {"podcastUnionV2": {"__typename": "NotFound"}}}`)
	})
	_, err := callCatalog(t.Context(), client, "fixture-token", catalogRequest(t, "show", "episodes", showURI))
	assert.EqualError(t, err, "podcast not found")
}

func TestCatalogPodcastSearch(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch op, _ := pfOperation(t, r); op {
		case "searchPodcasts":
			fmt.Fprint(w, `{"data": {"searchV2": {"podcasts": {"items": [{"__typename": "PodcastResponseWrapper", "data": {
				"__typename": "Podcast", "uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P", "name": "Huberman Lab",
				"publisher": {"name": "Scicomm Media"}, "mediaType": "MIXED"
			}}]}}}}`)
		case "searchEpisodes":
			fmt.Fprint(w, `{"data": {"searchV2": {"episodes": {"items": [{"__typename": "EpisodeResponseWrapper", "data": {
				"__typename": "Episode", "uri": "spotify:episode:4JIM6biMG5CQDsSMQFwG3O", "name": "Master Your Sleep",
				"releaseDate": {"isoString": "2021-01-11T13:05:00Z"},
				"podcastV2": {"data": {"uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P", "name": "Huberman Lab"}}
			}}]}}}}`)
		}
	})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"search", "--type", "podcast", "huberman"}, "Huberman Lab +Scicomm Media +spotify:show:"},
		{[]string{"search", "--type", "episode", "sleep"}, "Master Your Sleep +Huberman Lab +spotify:episode:"},
	} {
		r := catalogRequest(t, tc.args...)
		data, err := callCatalog(t.Context(), client, "fixture-token", r)
		require.NoError(t, err)
		var out bytes.Buffer
		require.NoError(t, Render(&out, r, data, false))
		assert.Regexp(t, tc.want, out.String())
	}
	data, err := callCatalog(t.Context(), client, "fixture-token", catalogRequest(t, "search", "--type", "episode", "sleep"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"release_date":"2021-01-11"`)
	assert.Contains(t, string(data), `"show":{"id":"79CkJF3UJTHFV8Dse3Oy0P","name":"Huberman Lab","type":"show"`)
}

func TestWebAPIBrowsePassesThrough(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		fmt.Fprint(w, `{"items": []}`)
	}))
	defer srv.Close()
	for _, args := range [][]string{
		{"album", "tracks", fixtureAlbumURI},
		{"artist", "albums", "4tZwfgrHOc3mvqYlEYSvVi"},
		{"show", "episodes", showURI},
	} {
		_, err := callWebAPI(t.Context(), srv.Client(), srv.URL+"/v1", "oauth-token", catalogRequest(t, args...))
		require.NoError(t, err, strings.Join(args, " "))
	}
	assert.Equal(t, []string{
		"/v1/albums/4aawyAB9vmqN3uQ7FjRGTy/tracks?limit=50&offset=0",
		"/v1/artists/4tZwfgrHOc3mvqYlEYSvVi/albums?include_groups=album%2Csingle%2Ccompilation&limit=20&offset=0",
		"/v1/shows/79CkJF3UJTHFV8Dse3Oy0P/episodes?limit=20&offset=0",
	}, paths)
}

func TestWebAPIQueueRemoveNeedsConnect(t *testing.T) {
	testutil.NoHTTP(t)
	r := catalogRequest(t, "queue", "remove", fixtureTrackURI)
	_, err := callWebAPI(t.Context(), spotifyHTTP(), "https://api.spotify.com/v1", "oauth-token", r)
	require.ErrorContains(t, err, "--transport connect")
}

func TestCatalogPathID(t *testing.T) {
	assert.Equal(t, "4aawyAB9vmqN3uQ7FjRGTy", catalogPathID("/albums/4aawyAB9vmqN3uQ7FjRGTy/tracks", "/albums/", "/tracks", "album"))
	for _, path := range []string{"/albums/x/tracks", "/albums/4aawyAB9vmqN3uQ7FjRGTy", "/albums//tracks", "/artists/4aawyAB9vmqN3uQ7FjRGTy/tracks"} {
		assert.Empty(t, catalogPathID(path, "/albums/", "/tracks", "album"), path)
	}
}
