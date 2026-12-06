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
		assert.Equal(t, "decorateContextTracks", op)
		// Unique track URIs only, in queue order; episodes are not tracks.
		assert.Equal(t, []any{fixtureTrackURI, fixtureTrackURI2}, vars["uris"])
		writeJSON(t, w, map[string]any{"data": map[string]any{"tracks": []any{
			decoratedTrack(fixtureTrackURI, "Catalog title"),
			map[string]any{"__typename": "NotFound"},
		}}})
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
	assert.Equal(t, 1, requests)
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
		`{"currently_playing":{"uri":"spotify:episode:e","type":"episode"},"queue":[]}`,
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
