package spotify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

// pfOperation decodes a pathfinder request inside an HTTP handler.
func pfOperation(t *testing.T, r *http.Request) (string, map[string]any) {
	t.Helper()
	var body struct {
		Operation string         `json:"operationName"`
		Variables map[string]any `json:"variables"`
	}
	assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
	return body.Operation, body.Variables
}

func fixtureTrackID(n int) string {
	return fmt.Sprintf("spotify:track:%022d", n)
}

func decoratedTrack(uri, name string) map[string]any {
	return map[string]any{
		"__typename":   "Track",
		"uri":          uri,
		"name":         name,
		"artists":      map[string]any{"items": []any{map[string]any{"profile": map[string]any{"name": "Band"}}}},
		"albumOfTrack": map[string]any{"name": "Record", "uri": fixtureAlbumURI},
		"duration":     map[string]any{"totalMilliseconds": 1000},
	}
}

func TestDecoratePlayerTracksQueue(t *testing.T) {
	requests := 0
	pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		op, vars := pfOperation(t, r)
		switch op {
		case "decorateContextTracks":
			// Unique track URIs only, in queue order.
			assert.Equal(t, []any{fixtureTrackURI, fixtureTrackURI2}, vars["uris"])
			writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": []any{
				decoratedTrack(fixtureTrackURI, "Catalog title"),
				map[string]any{"__typename": "NotFound"},
			}}})
		case "decorateContextEpisodesOrChapters":
			// Episodes need their own query, which rejects track URIs.
			assert.Equal(t, []any{"spotify:episode:e"}, vars["uris"])
			writeJSON(t, w, map[string]any{"data": map[string]any{"episodes": []any{
				map[string]any{"__typename": "NotFound"},
			}}})
		default:
			assert.Failf(t, "unexpected operation", "%s", op)
		}
	})
	snapshot := `{
		"currently_playing": {"uri": "` + fixtureTrackURI + `", "type": "track", "name": "", "duration_ms": 5},
		"queue": [
			{"uri": "` + fixtureTrackURI2 + `", "type": "track", "name": "Device title"},
			{"uri": "spotify:episode:e", "type": "episode", "name": "Talk"},
			{"uri": "` + fixtureTrackURI + `", "type": "track", "name": ""}
		]
	}`
	var notices bytes.Buffer
	data, err := decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), []byte(snapshot), &notices)
	require.NoError(t, err)
	assert.Empty(t, notices.String())
	assert.Equal(t, 2, requests)
	var view struct {
		Current map[string]any   `json:"currently_playing"`
		Queue   []map[string]any `json:"queue"`
	}
	require.NoError(t, json.Unmarshal(data, &view))
	require.Len(t, view.Queue, 3)
	for _, item := range []map[string]any{view.Current, view.Queue[2]} {
		assert.Equal(t, "Catalog title", item["name"])
		assert.Equal(t, "Band", item["artists"].([]any)[0].(map[string]any)["name"])
		assert.Equal(t, "Record", item["album"].(map[string]any)["name"])
	}
	// The snapshot's own values win; lookups only fill gaps.
	assert.Equal(t, float64(5), view.Current["duration_ms"])
	assert.Equal(t, "Device title", view.Queue[0]["name"])
	assert.Equal(t, map[string]any{"uri": "spotify:episode:e", "type": "episode", "name": "Talk"}, view.Queue[1])
}

func TestDecoratePlayerTracksRemembersTracks(t *testing.T) {
	var asked [][]any
	pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, vars := pfOperation(t, r)
		uris, _ := vars["uris"].([]any)
		asked = append(asked, uris)
		var tracks []any
		for _, uri := range uris {
			if uri == fixtureTrackURI2 {
				tracks = append(tracks, map[string]any{"__typename": "NotFound"})
				continue
			}
			tracks = append(tracks, decoratedTrack(uri.(string), "Catalog title"))
		}
		writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": tracks}})
	})
	c := newPFClient("fixture-token")
	c.tracks = &trackCache{}
	status := []byte(`{"item":{"uri":"` + fixtureTrackURI + `","type":"track","name":""}}`)
	queue := []byte(`{"queue":[{"uri":"` + fixtureTrackURI + `","type":"track"},{"uri":"` + fixtureTrackURI2 + `","type":"track"}]}`)
	for range 3 {
		data, err := decoratePlayerTracks(t.Context(), c, status, &bytes.Buffer{})
		require.NoError(t, err)
		assert.Contains(t, string(data), "Catalog title")
	}
	_, err := decoratePlayerTracks(t.Context(), c, queue, &bytes.Buffer{})
	require.NoError(t, err)
	_, err = decoratePlayerTracks(t.Context(), c, queue, &bytes.Buffer{})
	require.NoError(t, err)
	// Known tracks are looked up once; unknown ones each time.
	assert.Equal(t, [][]any{{fixtureTrackURI}, {fixtureTrackURI2}, {fixtureTrackURI2}}, asked)
}

func TestTrackCacheStartsOverWhenFull(t *testing.T) {
	c := &trackCache{}
	for i := range trackCacheLimit {
		c.store(map[string]objectMap{fixtureTrackID(i): {"name": "old"}})
	}
	found, missing := c.lookup([]string{fixtureTrackID(0)})
	require.Len(t, found, 1)
	require.Empty(t, missing)
	c.store(map[string]objectMap{"spotify:track:new": {"name": "new"}})
	found, missing = c.lookup([]string{fixtureTrackID(0), "spotify:track:new"})
	assert.Equal(t, map[string]objectMap{"spotify:track:new": {"name": "new"}}, found)
	assert.Equal(t, []string{fixtureTrackID(0)}, missing)

	var none *trackCache
	found, missing = none.lookup([]string{"a"})
	assert.Empty(t, found)
	assert.Equal(t, []string{"a"}, missing)
	none.store(map[string]objectMap{"a": {}})
}

func TestDecoratePlayerEpisodes(t *testing.T) {
	const episode = "spotify:episode:4JIM6biMG5CQDsSMQFwG3O"
	pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, _ := pfOperation(t, r)
		assert.Equal(t, "decorateContextEpisodesOrChapters", op)
		fmt.Fprint(w, `{"data": {"episodes": [{
			"__typename": "Episode", "uri": "`+episode+`", "name": "Master Your Sleep",
			"duration": {"totalMilliseconds": 4756767},
			"coverArt": {"sources": [{"url": "https://i.scdn.co/image/episode", "width": 640, "height": 640}]},
			"podcastV2": {"data": {"__typename": "Podcast", "uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P",
				"name": "Huberman Lab", "publisher": {"name": "Scicomm Media"}}}
		}]}}`)
	})
	snapshot := `{"item":{"uri":"` + episode + `","type":"episode","name":""},"is_playing":true}`
	var notices bytes.Buffer
	data, err := decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), []byte(snapshot), &notices)
	require.NoError(t, err)
	assert.Empty(t, notices.String())
	var view struct {
		Item map[string]any `json:"item"`
	}
	require.NoError(t, json.Unmarshal(data, &view))
	assert.Equal(t, "Master Your Sleep", view.Item["name"])
	assert.Equal(t, 4756767.0, view.Item["duration_ms"])
	assert.Equal(t, map[string]any{
		"uri": "spotify:show:79CkJF3UJTHFV8Dse3Oy0P", "id": "79CkJF3UJTHFV8Dse3Oy0P", "type": "show",
		"name": "Huberman Lab", "publisher": "Scicomm Media",
	}, view.Item["show"])
}

func TestDecoratePlayerKeepsTrackDetailsWhenEpisodesFail(t *testing.T) {
	testutil.Home(t)
	pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		if op, _ := pfOperation(t, r); op == "decorateContextTracks" {
			writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": []any{
				decoratedTrack(fixtureTrackURI, "Catalog title"),
			}}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"errors":[{"message":"PersistedQueryNotFound"}]}`)
	})
	snapshot := `{"currently_playing":{"uri":"` + fixtureTrackURI + `","type":"track"},"queue":[{"uri":"spotify:episode:e","type":"episode"}]}`
	var notices bytes.Buffer
	data, err := decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), []byte(snapshot), &notices)
	require.NoError(t, err)
	assert.Contains(t, notices.String(), "PersistedQueryNotFound")
	assert.Contains(t, string(data), "Catalog title")
}

func TestDecoratePlayerTracksBatches(t *testing.T) {
	var sizes []int
	pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, vars := pfOperation(t, r)
		uris, _ := vars["uris"].([]any)
		sizes = append(sizes, len(uris))
		writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": []any{}}})
	})
	queue := make([]objectMap, 120)
	for i := range queue {
		queue[i] = objectMap{"uri": fixtureTrackID(i), "type": "track", "name": ""}
	}
	snapshot, err := json.Marshal(objectMap{"queue": queue})
	require.NoError(t, err)
	_, err = decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), snapshot, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, []int{50, 50, 20}, sizes)
}

func TestDecoratePlayerTracksKeepsSnapshotOnFailure(t *testing.T) {
	testutil.Home(t)
	snapshot := []byte(`{"item":{"uri":"` + fixtureTrackURI + `","type":"track","name":""},"is_playing":true}`)
	for _, tc := range []struct {
		name     string
		status   int
		cooldown bool
	}{
		{"catalog error", http.StatusBadRequest, false},
		{"rate limited", http.StatusTooManyRequests, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"errors":[{"message":"PersistedQueryNotFound"}]}`)
			})
			var notices bytes.Buffer
			data, err := decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), snapshot, &notices)
			require.NoError(t, err)
			assert.Equal(t, snapshot, data)
			assert.Contains(t, notices.String(), "without track details")
			until, err := ActiveCooldown(time.Now())
			require.NoError(t, err)
			assert.Equal(t, tc.cooldown, !until.IsZero(), "cooldown recorded")
		})
	}
}

func TestDecoratePlayerTracksSkipsWithoutTracks(t *testing.T) {
	pfFixtureServer(t, func(http.ResponseWriter, *http.Request) {
		assert.Fail(t, "no lookup expected")
	})
	for _, snapshot := range []string{
		"null",
		`{"devices":[{"id":"desk"}]}`,
		`{"currently_playing":{"uri":"spotify:show:s","type":"show"},"queue":[]}`,
	} {
		data, err := decoratePlayerTracks(t.Context(), newPFClient("fixture-token"), []byte(snapshot), &bytes.Buffer{})
		require.NoError(t, err)
		assert.Equal(t, snapshot, string(data))
	}
}

func TestCatalogTrackInfo(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, vars := pfOperation(t, r)
		assert.Equal(t, "getTrack", op)
		uri, _ := vars["uri"].(string)
		mu.Lock()
		asked[uri]++
		mu.Unlock()
		if uri != fixtureTrackURI {
			writeJSON(t, w, map[string]any{"data": map[string]any{"trackUnion": map[string]any{
				"__typename": "NotFound",
			}}})
			return
		}
		track := decoratedTrack(uri, "One More Time")
		track["playcount"] = "1234567"
		writeJSON(t, w, map[string]any{"data": map[string]any{"trackUnion": track}})
	})
	r, err := testutil.BuildRequest([]string{"track", "info", fixtureTrackURI, fixtureTrackURI2, fixtureTrackURI})
	require.NoError(t, err)
	data, err := callCatalog(t.Context(), client, "fixture-token", r)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{fixtureTrackURI: 1, fixtureTrackURI2: 1}, asked, "one lookup per distinct track")
	var out struct {
		Tracks []map[string]any `json:"tracks"`
	}
	require.NoError(t, json.Unmarshal(data, &out))
	require.Len(t, out.Tracks, 3)
	assert.Equal(t, "One More Time", out.Tracks[0]["name"])
	assert.Equal(t, float64(1234567), out.Tracks[0]["playcount"])
	assert.Nil(t, out.Tracks[1], "unknown track")
	assert.Equal(t, out.Tracks[0], out.Tracks[2])

	var text bytes.Buffer
	require.NoError(t, Render(&text, r, data, false))
	lines := strings.Split(strings.TrimSpace(text.String()), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"1", "One", "More", "Time", "Band", "Record", "0:01", "1,234,567", "plays", fixtureTrackURI},
		strings.Fields(lines[0]))
	assert.Equal(t, []string{"2", "(unavailable)", fixtureTrackURI2}, strings.Fields(lines[1]))
}

func TestCatalogTrackInfoStopsOnRateLimit(t *testing.T) {
	var calls atomic.Int32
	client := pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	args := []string{"track", "info"}
	for i := range 20 {
		args = append(args, fixtureTrackID(i))
	}
	r, err := testutil.BuildRequest(args)
	require.NoError(t, err)
	_, err = callCatalog(t.Context(), client, "fixture-token", r)
	var limit *rateLimitError
	require.ErrorAs(t, err, &limit)
	assert.LessOrEqual(t, calls.Load(), int32(lookupConcurrency), "lookups continued after a 429")
}

func TestWebAPITrackInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer oauth-token", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/tracks/3n3Ppam7vgaVa1iaRUc9Lp":
			fmt.Fprint(w, `{"name":"Found","uri":"spotify:track:3n3Ppam7vgaVa1iaRUc9Lp","album":{"images":[{"url":"https://img"}]}}`)
		case "/v1/tracks/0DiWol3AO6WpXZgp0goxAV":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"status":404,"message":"Resource not found"}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	r, err := testutil.BuildRequest([]string{"track", "info", fixtureTrackURI, fixtureTrackURI2})
	require.NoError(t, err)
	data, err := callWebAPI(t.Context(), srv.Client(), srv.URL+"/v1", "oauth-token", r)
	require.NoError(t, err)
	assert.JSONEq(t, `{"tracks":[
		{"name":"Found","uri":"spotify:track:3n3Ppam7vgaVa1iaRUc9Lp","album":{"images":[{"url":"https://img"}]}},
		null
	]}`, string(data))

	r, err = testutil.BuildRequest([]string{"track", "info", fixtureTrackID(1)})
	require.NoError(t, err)
	_, err = callWebAPI(t.Context(), srv.Client(), srv.URL+"/v1", "oauth-token", r)
	require.ErrorContains(t, err, "Spotify HTTP 400")
}

func TestGroupDigits(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 2592720581: "2,592,720,581", -1234: "-1,234"} {
		assert.Equal(t, want, groupDigits(n))
	}
}

func artistOverviewFixture() map[string]any {
	top := func(uri, plays string) map[string]any {
		return map[string]any{"track": map[string]any{
			"uri":          uri,
			"name":         "Hit " + plays,
			"playcount":    plays,
			"artists":      map[string]any{"items": []any{map[string]any{"profile": map[string]any{"name": "Band"}}}},
			"albumOfTrack": map[string]any{"uri": fixtureAlbumURI},
		}}
	}
	return map[string]any{"data": map[string]any{"artistUnion": map[string]any{
		"__typename": "Artist",
		"uri":        "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi",
		"profile":    map[string]any{"name": "Band"},
		"stats":      map[string]any{"followers": 10, "monthlyListeners": 1234567},
		"visuals":    map[string]any{"avatarImage": map[string]any{"sources": []any{map[string]any{"url": "https://img/band"}}}},
		"discography": map[string]any{"topTracks": map[string]any{"items": []any{
			top(fixtureTrackURI, "500"),
			top(fixtureTrackURI2, "9000"),
		}}},
	}}}
}

func TestCatalogArtistTop(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		op, vars := pfOperation(t, r)
		switch op {
		case "queryArtistOverview":
			assert.Equal(t, "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi", vars["uri"])
			writeJSON(t, w, artistOverviewFixture())
		case "decorateContextTracks":
			assert.Equal(t, []any{fixtureTrackURI, fixtureTrackURI2}, vars["uris"])
			writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": []any{
				decoratedTrack(fixtureTrackURI, "ignored"),
			}}})
		default:
			assert.Failf(t, "unexpected operation", "%s", op)
		}
	})
	r, err := testutil.BuildRequest([]string{"artist", "top", "4tZwfgrHOc3mvqYlEYSvVi"})
	require.NoError(t, err)
	data, err := callCatalog(t.Context(), client, "fixture-token", r)
	require.NoError(t, err)
	var out struct {
		Artist map[string]any   `json:"artist"`
		Tracks []map[string]any `json:"tracks"`
	}
	require.NoError(t, json.Unmarshal(data, &out))
	assert.Equal(t, "Band", out.Artist["name"])
	assert.Equal(t, float64(1234567), out.Artist["monthly_listeners"])
	assert.Equal(t, float64(10), out.Artist["followers"])
	assert.Equal(t, []any{map[string]any{"url": "https://img/band"}}, out.Artist["images"])
	require.Len(t, out.Tracks, 2)
	// Spotify's order is kept; the lookup only fills in the album name.
	assert.Equal(t, "Hit 500", out.Tracks[0]["name"])
	assert.Equal(t, "Record", out.Tracks[0]["album"].(map[string]any)["name"])
	assert.Equal(t, float64(9000), out.Tracks[1]["playcount"])
	assert.NotContains(t, out.Tracks[1]["album"], "name")

	var text bytes.Buffer
	require.NoError(t, Render(&text, r, data, false))
	lines := strings.Split(text.String(), "\n")
	assert.Equal(t, "Band (1,234,567 monthly listeners)", lines[0])
	assert.True(t, strings.HasPrefix(lines[1], "1  Hit 500"), "rank column widened: %q", lines[1])
}

func TestCatalogArtistTopAlbumLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		limited bool
	}{
		{"catalog error", http.StatusBadRequest, false},
		{"rate limited", http.StatusTooManyRequests, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
				if op, _ := pfOperation(t, r); op == "queryArtistOverview" {
					writeJSON(t, w, artistOverviewFixture())
					return
				}
				w.WriteHeader(tc.status)
			})
			r, err := testutil.BuildRequest([]string{"artist", "top", "4tZwfgrHOc3mvqYlEYSvVi"})
			require.NoError(t, err)
			data, err := callCatalog(t.Context(), client, "fixture-token", r)
			if tc.limited {
				var limit *rateLimitError
				require.ErrorAs(t, err, &limit)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, string(data), "Hit 9000")
		})
	}
}

func TestArtistTopNeedsCookieLogin(t *testing.T) {
	testutil.NoHTTP(t)
	r, err := testutil.BuildRequest([]string{"artist", "top", "4tZwfgrHOc3mvqYlEYSvVi"})
	require.NoError(t, err)
	_, err = callWebAPI(t.Context(), spotifyHTTP(), "https://api.spotify.com/v1", "oauth-token", r)
	require.ErrorContains(t, err, "--mode cookies")
}

func TestArtistTopTracksID(t *testing.T) {
	assert.Equal(t, "4tZwfgrHOc3mvqYlEYSvVi", artistTopTracksID("/artists/4tZwfgrHOc3mvqYlEYSvVi/top-tracks"))
	for _, path := range []string{
		"/artists/4tZwfgrHOc3mvqYlEYSvVi", "/artists/../top-tracks", "/artists/x/top-tracks",
		"/tracks/4tZwfgrHOc3mvqYlEYSvVi/top-tracks",
	} {
		assert.Empty(t, artistTopTracksID(path), path)
	}
}
