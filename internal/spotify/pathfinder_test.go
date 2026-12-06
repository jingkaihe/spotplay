package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"spotplay/internal/testutil"
)

const (
	fixtureTrackURI  = "spotify:track:3n3Ppam7vgaVa1iaRUc9Lp"
	fixtureTrackURI2 = "spotify:track:0DiWol3AO6WpXZgp0goxAV"
	fixtureAlbumURI  = "spotify:album:4aawyAB9vmqN3uQ7FjRGTy"
	fixturePlaylist  = "1rqfUOM7dVvfSQ9TIT1fu5"
	fixtureNewList   = "spotify:playlist:5rpIqCVAUNK5QJJNkmONvI"
)

func writeJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Fatal(err)
	}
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
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("wrong method or token")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["operationName"] != "searchTracks" {
			t.Errorf("operation = %v", body["operationName"])
		}
		vars := body["variables"].(map[string]any)
		if vars["searchTerm"] != "one more time" || vars["limit"] != float64(3) {
			t.Errorf("variables = %v", vars)
		}
		writeJSON(t, w, pfTracksPage(
			map[string]any{"item": map[string]any{"data": map[string]any{
				"uri": fixtureTrackURI, "name": "One More Time",
				"artists":      map[string]any{"items": []any{map[string]any{"profile": map[string]any{"name": "Daft Punk"}}}},
				"albumOfTrack": map[string]any{"name": "Discovery"},
				"duration":     map[string]any{"milliseconds": 320000},
			}}},
			map[string]any{"item": map[string]any{"data": map[string]any{
				"uri": fixtureTrackURI2, "name": "Other",
				"artists": map[string]any{"items": []any{map[string]any{"profile": map[string]any{"name": "X"}}}},
			}}},
		))
	})
	r, err := testutil.BuildRequest([]string{"search", "--limit", "3", "one more time"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := callCatalog(context.Background(), client, "fixture-token", r)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Tracks struct {
			Items []map[string]any `json:"items"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Tracks.Items) != 2 {
		t.Fatalf("items = %d", len(page.Tracks.Items))
	}
	first := page.Tracks.Items[0]
	if first["name"] != "One More Time" || first["uri"] != fixtureTrackURI {
		t.Errorf("first item = %v", first)
	}
	if _, ok := first["duration_ms"].(float64); !ok {
		t.Errorf("duration not mapped: %v", first)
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
		t.Errorf("unexpected operation %v", body["operationName"])
	})
	ctx := context.Background()
	r, err := testutil.BuildRequest([]string{"playlist", "list", "--limit", "5"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := callCatalog(ctx, client, "fixture-token", r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Mine") {
		t.Fatalf("playlist page: %s", data)
	}

	r, err = testutil.BuildRequest([]string{"library", "list", "--limit", "5"})
	if err != nil {
		t.Fatal(err)
	}
	data, err = callCatalog(ctx, client, "fixture-token", r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Liked") {
		t.Fatalf("library page: %s", data)
	}

	r, err = testutil.BuildRequest([]string{"library", "contains", fixtureTrackURI, fixtureAlbumURI})
	if err != nil {
		t.Fatal(err)
	}
	data, err = callCatalog(ctx, client, "fixture-token", r)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[true,false]" {
		t.Fatalf("contains: %s", data)
	}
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
			if vars["playlistUri"] != "spotify:playlist:"+fixturePlaylist {
				t.Errorf("add vars = %v", vars)
			}
			writeJSON(t, w, map[string]any{"data": map[string]any{"addItemsToPlaylist": map[string]any{"__typename": "AddItemsToPlaylistPayload"}}})
		case "fetchPlaylistContents":
			writeJSON(t, w, map[string]any{"data": map[string]any{"playlistV2": map[string]any{"content": map[string]any{"items": []any{
				map[string]any{"uid": "u9", "itemV2": map[string]any{"data": map[string]any{"uri": fixtureTrackURI, "name": "T"}}},
			}}}}})
		case "removeFromPlaylist":
			removed = true
			vars := body["variables"].(map[string]any)
			uids, _ := vars["uids"].([]any)
			if len(uids) != 1 || uids[0] != "u9" {
				t.Errorf("remove uids = %v", vars["uids"])
			}
			writeJSON(t, w, map[string]any{"data": map[string]any{"removeItemsFromPlaylist": map[string]any{"__typename": "RemoveItemsFromPlaylistPayload"}}})
		default:
			t.Errorf("unexpected operation %v", body["operationName"])
		}
	})
	ctx := context.Background()
	r, err := testutil.BuildRequest([]string{"playlist", "add", fixturePlaylist, fixtureTrackURI})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callCatalog(ctx, client, "fixture-token", r); err != nil {
		t.Fatal(err)
	}
	r, err = testutil.BuildRequest([]string{"playlist", "remove", fixturePlaylist, fixtureTrackURI})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callCatalog(ctx, client, "fixture-token", r); err != nil {
		t.Fatal(err)
	}
	if !added || !removed {
		t.Fatalf("add=%v remove=%v", added, removed)
	}

	r, err = testutil.BuildRequest([]string{"playlist", "create", "Fresh"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := callCatalog(ctx, client, "fixture-token", r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), fixtureNewList) {
		t.Fatalf("create: %s", data)
	}
}

func TestCatalogSearchError(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "{\"errors\":[{\"message\":\"Unknown operation\"}]}")
	})
	r, err := testutil.BuildRequest([]string{"search", "x"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = callCatalog(context.Background(), client, "fixture-token", r)
	if err == nil || !strings.Contains(err.Error(), "Unknown operation") {
		t.Fatalf("error: %v", err)
	}
}

func TestCatalogSearchQueryEncoding(t *testing.T) {
	client := pfFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		vars := body["variables"].(map[string]any)
		if vars["searchTerm"] != "A & B" {
			t.Errorf("searchTerm = %v", vars["searchTerm"])
		}
		writeJSON(t, w, pfTracksPage())
	})
	r, err := testutil.BuildRequest([]string{"search", "A", "&", "B"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callCatalog(context.Background(), client, "fixture-token", r); err != nil {
		t.Fatal(err)
	}
}
