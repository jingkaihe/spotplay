package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

const (
	fixtureTrackURI  = "spotify:track:3n3Ppam7vgaVa1iaRUc9Lp"
	fixtureTrackURI2 = "spotify:track:0DiWol3AO6WpXZgp0goxAV"
	fixtureAlbumURI  = "spotify:album:4aawyAB9vmqN3uQ7FjRGTy"
	fixturePlaylist  = "1rqfUOM7dVvfSQ9TIT1fu5"
	fixtureNewList   = "spotify:playlist:5rpIqCVAUNK5QJJNkmONvI"
)

// writeJSON runs inside HTTP handlers, so it must not stop the test goroutine.
func writeJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	assert.NoError(t, json.NewEncoder(w).Encode(payload))
}

func pfFixtureServer(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(func() { srv.Close(); pfTestBase = "" })
	pfTestBase = srv.URL
	return srv.Client()
}

func pfTracksPage(items ...any) map[string]any {
	return map[string]any{"data": map[string]any{"searchV2": map[string]any{"tracksV2": map[string]any{"items": items}}}}
}

func TestCatalogSearchTracks(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
		var body map[string]any
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			return
		}
		assert.Equal(t, "searchTracks", body["operationName"])
		vars := body["variables"].(map[string]any)
		assert.Equal(t, "one more time", vars["searchTerm"])
		assert.Equal(t, float64(3), vars["limit"])
		writeJSON(t, w, pfTracksPage(
			map[string]any{"item": map[string]any{"data": map[string]any{
				"uri": fixtureTrackURI, "name": "One More Time",
				"artists": map[string]any{"items": []any{map[string]any{
					"uri":     "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi",
					"profile": map[string]any{"name": "Daft Punk"},
				}}},
				"albumOfTrack": map[string]any{
					"name": "Discovery",
					"uri":  fixtureAlbumURI,
					"coverArt": map[string]any{"sources": []any{
						map[string]any{"url": "https://i.scdn.co/image/small", "height": 64, "width": 64},
						map[string]any{"url": "javascript:alert(1)", "height": 900, "width": 900},
						map[string]any{"url": "https://i.scdn.co/image/large", "height": 640, "width": 640},
					}},
				},
				"duration":      map[string]any{"totalMilliseconds": 320000},
				"contentRating": map[string]any{"label": "EXPLICIT"},
				"playability":   map[string]any{"playable": true},
			}}},
			map[string]any{"item": map[string]any{"data": map[string]any{
				"uri": fixtureTrackURI2, "name": "Other",
				"artists": map[string]any{"items": []any{map[string]any{"profile": map[string]any{"name": "X"}}}},
			}}},
		))
	})
	r, err := testutil.BuildRequest([]string{"search", "--limit", "3", "one more time"})
	require.NoError(t, err)
	data, err := callCatalog(context.Background(), client, "fixture-token", r)
	require.NoError(t, err)
	var page struct {
		Tracks struct {
			Items []map[string]any `json:"items"`
		} `json:"tracks"`
	}
	require.NoError(t, json.Unmarshal(data, &page))
	require.Len(t, page.Tracks.Items, 2)
	first := page.Tracks.Items[0]
	assert.Equal(t, "One More Time", first["name"])
	assert.Equal(t, fixtureTrackURI, first["uri"])
	assert.Equal(t, "3n3Ppam7vgaVa1iaRUc9Lp", first["id"])
	assert.Equal(t, "track", first["type"])
	assert.Equal(t, float64(320000), first["duration_ms"])
	assert.Equal(t, true, first["explicit"])
	assert.Equal(t, true, first["is_playable"])
	assert.Equal(t, []any{map[string]any{
		"name": "Daft Punk",
		"uri":  "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi",
		"id":   "4tZwfgrHOc3mvqYlEYSvVi",
		"type": "artist",
	}}, first["artists"])
	assert.Equal(t, map[string]any{
		"name": "Discovery",
		"uri":  fixtureAlbumURI,
		"id":   "4aawyAB9vmqN3uQ7FjRGTy",
		"type": "album",
		"images": []any{
			map[string]any{"url": "https://i.scdn.co/image/large", "height": float64(640), "width": float64(640)},
			map[string]any{"url": "https://i.scdn.co/image/small", "height": float64(64), "width": float64(64)},
		},
	}, first["album"])
	// Absent catalog fields stay absent instead of reading as false or zero.
	second := page.Tracks.Items[1]
	for _, key := range []string{"explicit", "is_playable", "playcount", "album", "duration_ms"} {
		assert.NotContains(t, second, key)
	}
}

func TestCatalogTrackItemFromGetTrack(t *testing.T) {
	// getTrack splits artists and reports play counts as decimal strings.
	item := pfTrackItem(objectMap{
		"uri":          fixtureTrackURI,
		"name":         "One More Time",
		"playcount":    "449250392",
		"firstArtist":  objectMap{"items": []any{objectMap{"uri": "spotify:artist:a", "profile": objectMap{"name": "Lead"}}}},
		"otherArtists": objectMap{"items": []any{objectMap{"profile": objectMap{"name": "Guest"}}}},
		"albumOfTrack": objectMap{"uri": "not-a-uri"},
	})
	require.NotNil(t, item)
	assert.Equal(t, int64(449250392), item["playcount"])
	assert.Equal(t, []objectMap{
		{"name": "Lead", "uri": "spotify:artist:a", "id": "a", "type": "artist"},
		{"name": "Guest"},
	}, item["artists"])
	assert.Equal(t, objectMap{"uri": "not-a-uri"}, item["album"])
}

func TestCatalogEntityImages(t *testing.T) {
	sources := func(url string) objectMap {
		return objectMap{"sources": []any{objectMap{"url": url}}}
	}
	for name, entity := range map[string]objectMap{
		"album":    {"coverArt": sources("https://img/album")},
		"artist":   {"visuals": objectMap{"avatarImage": sources("https://img/artist")}},
		"playlist": {"images": objectMap{"items": []any{sources("https://img/playlist"), sources("https://img/other")}}},
	} {
		entity["uri"] = "spotify:" + name + ":x"
		item := pfTrackItem(entity)
		require.NotNil(t, item, name)
		assert.Equal(t, []objectMap{{"url": "https://img/" + name}}, item["images"], name)
	}
}

func TestCatalogLibraryAndContains(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["operationName"] == "libraryV3" {
			writeJSON(t, w, map[string]any{"data": map[string]any{"me": map[string]any{"libraryV3": map[string]any{
				"totalCount": 2,
				"items": []any{
					map[string]any{"item": map[string]any{"_uri": "spotify:playlist:4y85MI3qRoui5GPSHWl8Op", "data": map[string]any{"name": "Mine", "owner": map[string]any{"name": "me"}}}},
					map[string]any{"item": map[string]any{"_uri": fixtureAlbumURI, "data": map[string]any{"name": "Album"}}},
				},
			}}}})
			return
		}
		if body["operationName"] == "areEntitiesInLibrary" {
			writeJSON(t, w, map[string]any{"data": map[string]any{"lookup": []any{
				map[string]any{"data": map[string]any{"saved": true}},
				map[string]any{"data": map[string]any{"saved": false}},
			}}})
			return
		}
		if body["operationName"] == "fetchPlaylistContents" {
			writeJSON(t, w, map[string]any{"data": map[string]any{"playlistV2": map[string]any{"content": map[string]any{"items": []any{
				map[string]any{"uid": "u1", "itemV2": map[string]any{"data": map[string]any{"uri": fixtureTrackURI, "name": "Liked"}}},
			}}}}})
			return
		}
		assert.Failf(t, "unexpected operation", "%v", body["operationName"])
	})
	ctx := context.Background()
	r, err := testutil.BuildRequest([]string{"playlist", "list", "--limit", "5"})
	require.NoError(t, err)
	data, err := callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	require.Contains(t, string(data), "Mine", "playlist page")

	r, err = testutil.BuildRequest([]string{"library", "list", "--limit", "5"})
	require.NoError(t, err)
	data, err = callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	require.Contains(t, string(data), "Liked", "library page")

	r, err = testutil.BuildRequest([]string{"library", "contains", fixtureTrackURI, fixtureAlbumURI})
	require.NoError(t, err)
	data, err = callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	require.Equal(t, "[true,false]", string(data))
}

func TestCatalogPlaylistWriteCycle(t *testing.T) {
	var added, removed bool
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/playlist/v2/playlist") && r.Method == http.MethodPost {
			writeJSON(t, w, map[string]any{"uri": fixtureNewList, "revision": "r"})
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		switch body["operationName"] {
		case "addToPlaylist":
			added = true
			vars := body["variables"].(map[string]any)
			assert.Equal(t, "spotify:playlist:"+fixturePlaylist, vars["playlistUri"])
			writeJSON(t, w, map[string]any{"data": map[string]any{"addItemsToPlaylist": map[string]any{"__typename": "AddItemsToPlaylistPayload"}}})
		case "fetchPlaylistContents":
			writeJSON(t, w, map[string]any{"data": map[string]any{"playlistV2": map[string]any{"content": map[string]any{"items": []any{
				map[string]any{"uid": "u9", "itemV2": map[string]any{"data": map[string]any{"uri": fixtureTrackURI, "name": "T"}}},
			}}}}})
		case "removeFromPlaylist":
			removed = true
			vars := body["variables"].(map[string]any)
			assert.Equal(t, []any{"u9"}, vars["uids"])
			writeJSON(t, w, map[string]any{"data": map[string]any{"removeItemsFromPlaylist": map[string]any{"__typename": "RemoveItemsFromPlaylistPayload"}}})
		default:
			assert.Failf(t, "unexpected operation", "%v", body["operationName"])
		}
	})
	ctx := context.Background()
	r, err := testutil.BuildRequest([]string{"playlist", "add", fixturePlaylist, fixtureTrackURI})
	require.NoError(t, err)
	_, err = callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	r, err = testutil.BuildRequest([]string{"playlist", "remove", fixturePlaylist, fixtureTrackURI})
	require.NoError(t, err)
	_, err = callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	require.True(t, added, "addToPlaylist not sent")
	require.True(t, removed, "removeFromPlaylist not sent")

	r, err = testutil.BuildRequest([]string{"playlist", "create", "Fresh"})
	require.NoError(t, err)
	data, err := callCatalog(ctx, client, "fixture-token", r)
	require.NoError(t, err)
	var created map[string]any
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Equal(t, map[string]any{
		"uri":  fixtureNewList,
		"id":   "5rpIqCVAUNK5QJJNkmONvI",
		"type": "playlist",
		"name": "Fresh",
	}, created)
}

func TestCatalogSearchError(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "{\"errors\":[{\"message\":\"Unknown operation\"}]}")
	})
	r, err := testutil.BuildRequest([]string{"search", "x"})
	require.NoError(t, err)
	_, err = callCatalog(context.Background(), client, "fixture-token", r)
	require.ErrorContains(t, err, "Unknown operation")
}

func TestCatalogSearchQueryEncoding(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		vars := body["variables"].(map[string]any)
		assert.Equal(t, "A & B", vars["searchTerm"])
		writeJSON(t, w, pfTracksPage())
	})
	r, err := testutil.BuildRequest([]string{"search", "A", "&", "B"})
	require.NoError(t, err)
	_, err = callCatalog(context.Background(), client, "fixture-token", r)
	require.NoError(t, err)
}
