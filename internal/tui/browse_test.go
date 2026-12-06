package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	artistURI   = "spotify:artist:4tZwfgrHOc3mvqYlEYSvVi"
	albumURI    = "spotify:album:4aawyAB9vmqN3uQ7FjRGTy"
	playlistURI = "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M"
)

func trackJSON(n int, album string) string {
	return fmt.Sprintf(`{"uri": "spotify:track:%022d", "type": "track", "name": "Track %d", "duration_ms": %d,
		"artists": [{"name": "Band", "uri": %q}], "album": {"name": "Record", "uri": %q}}`,
		n, n, 60000+n*1000, artistURI, album)
}

func tracksPage(from, to int, next bool) string {
	var items []string
	for n := from; n <= to; n++ {
		items = append(items, trackJSON(n, albumURI))
	}
	return fmt.Sprintf(`{"items": [%s], "next": %t}`, strings.Join(items, ","), next)
}

func typeText(h *harness, text string) {
	for _, r := range text {
		h.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestParsePageShapes(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       []string
		more       bool
	}{
		{"page", tracksPage(1, 2, true), []string{"Track 1", "Track 2"}, true},
		{"last page", tracksPage(1, 1, false), []string{"Track 1"}, false},
		{"search", `{"albums": {"items": [{"uri": "spotify:album:a", "name": "A"}], "next": true}}`, []string{"A"}, true},
		{"web api next", `{"items": [{"uri": "spotify:album:a", "name": "A"}], "next": "https://api.spotify.com/v1/x?offset=1"}`, []string{"A"}, true},
		{"web api end", `{"items": [{"uri": "spotify:album:a", "name": "A"}], "next": null}`, []string{"A"}, false},
		{"artist top", `{"artist": {"name": "Band"}, "tracks": [` + trackJSON(1, albumURI) + `]}`, []string{"Track 1"}, false},
		{"wrapped", `{"items": [{"added_at": "x", "track": {"uri": "spotify:track:t", "name": "Wrapped"}}, null, {"uri": ""}]}`, []string{"Wrapped"}, false},
		{"empty", `{"items": []}`, nil, false},
		{"null", "null", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, more, err := parsePage([]byte(tc.data))
			require.NoError(t, err)
			var names []string
			for _, it := range items {
				names = append(names, it.Name)
			}
			assert.Equal(t, tc.want, names)
			assert.Equal(t, tc.more, more)
		})
	}
	for _, data := range []string{"[", "[1]", `{"a": 1, "b": 2}`} {
		_, _, err := parsePage([]byte(data))
		assert.ErrorContains(t, err, "unreadable list", data)
	}
}

func TestParsePageDetails(t *testing.T) {
	items, _, err := parsePage([]byte(`{"items": [
		{"uri": "spotify:album:a", "name": "LP", "album_type": "single", "release_date": "2026-03-06",
		 "artists": [{"name": "Band", "uri": "spotify:artist:b"}]},
		{"uri": "spotify:playlist:p", "name": "Mix", "owner": {"display_name": "Jing"}},
		{"uri": "spotify:artist:b", "name": "Band"},
		{"uri": "spotify:album:c", "name": "Undated"}
	]}`))
	require.NoError(t, err)
	require.Len(t, items, 4)
	assert.Equal(t, "album", items[0].Type, "the type comes from the URI")
	assert.Equal(t, "2026 · Single", items[0].Detail)
	assert.Equal(t, []string{"spotify:artist:b"}, items[0].ArtistURIs)
	assert.Equal(t, "by Jing", items[1].Detail)
	assert.Equal(t, "artist", items[2].Type)
	assert.Empty(t, items[3].Detail)
}

func TestSearch(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"search --type album --limit 10 --offset 0 -- daft punk": `{"albums": {"items": [
			{"uri": "spotify:album:4aawyAB9vmqN3uQ7FjRGTy", "name": "Discovery", "artists": [{"name": "Daft Punk"}], "release_date": "2001", "album_type": "album"}
		]}}`,
		"search --type playlist --limit 10 --offset 0 -- daft punk": `{"playlists": {"items": []}}`,
		"search --type track --limit 10 --offset 0 -- nightcall":    `{"tracks": {"items": [` + trackJSON(1, albumURI) + `]}}`,
	}
	h := newHarness(t, p, nil)
	h.press("/")
	require.True(t, h.m.searching)
	// Typed keys go to the search box, not to playback.
	typeText(h, "daft punk")
	h.press("tab", "tab")
	assert.Empty(t, p.sent)
	view := h.view()
	assert.Contains(t, view, "Search daft punk")
	assert.Contains(t, view, "enter search")
	h.press("enter")
	assert.False(t, h.m.searching)
	assert.Equal(t, []string{"search --type album --limit 10 --offset 0 -- daft punk"}, p.reads)
	view = h.view()
	assert.Contains(t, view, "Search “daft punk”")
	assert.Contains(t, view, "Discovery  Daft Punk")
	assert.Contains(t, view, "2001 · Album")

	h.press("tab")
	assert.Contains(t, h.view(), "No playlists found")
	h.press("shift+tab")
	assert.Len(t, p.reads, 2, "a loaded tab is not searched again")

	// Refining replaces the search rather than piling up history.
	h.press("/")
	assert.Equal(t, "daft punk", h.m.search.Value())
	for range len("daft punk") {
		h.press("backspace")
	}
	typeText(h, "nightcall")
	h.press("shift+tab", "shift+tab", "enter")
	assert.Len(t, h.m.lists, 2)
	assert.Contains(t, h.view(), "Track 1  Band")
	h.send(tea.WindowSizeMsg{Width: 120, Height: 32})
	assert.Contains(t, h.view(), "Track 1  Band · Record", "wide terminals show the album")

	h.press("/", "esc")
	assert.False(t, h.m.searching)
	h.press("esc")
	assert.Len(t, h.m.lists, 1)
	assert.Contains(t, h.view(), "Up next")
}

func TestBrowseArtistAlbumAndPlayInContext(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"search --type artist --limit 10 --offset 0 -- band":  `{"artists": {"items": [{"uri": "` + artistURI + `", "name": "Band"}]}}`,
		"artist top -- " + artistURI:                          `{"artist": {"name": "Band"}, "tracks": [` + trackJSON(1, albumURI) + "," + trackJSON(2, albumURI) + `]}`,
		"artist albums --limit 50 --offset 0 -- " + artistURI: `{"items": [{"uri": "` + albumURI + `", "name": "Record", "artists": [{"name": "Band"}]}]}`,
		"album tracks --limit 50 --offset 0 -- " + albumURI:   tracksPage(1, 3, false),
	}
	h := newHarness(t, p, nil)
	h.press("/")
	typeText(h, "band")
	h.press("tab", "enter", "enter")
	assert.Contains(t, h.view(), "Artist · Band")
	assert.Contains(t, h.view(), "Popular · Albums")
	assert.Contains(t, h.view(), "Track 2")

	h.press("j", "enter")
	require.Len(t, p.sent, 1)
	assert.Equal(t, "PUT /me/player/play?", requestQuery(p.sent[0]))
	assert.Equal(t, map[string]any{
		"context_uri": artistURI,
		"offset":      map[string]any{"uri": "spotify:track:0000000000000000000002"},
	}, p.sent[0].Body, "popular tracks play in the artist")
	assert.Equal(t, "Track 2", h.m.playback.Item.Name)

	h.press("tab", "enter")
	assert.Contains(t, h.view(), "Album · Record — Band")
	h.press("G", "enter")
	require.Len(t, p.sent, 2)
	assert.Equal(t, map[string]any{
		"context_uri": albumURI,
		"offset":      map[string]any{"uri": "spotify:track:0000000000000000000003"},
	}, p.sent[1].Body)

	h.press("esc", "esc", "esc")
	assert.Len(t, h.m.lists, 1)
}

func TestSearchedTracksPlayOnTheirOwn(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"search --type track --limit 10 --offset 0 -- one": `{"tracks": {"items": [` + trackJSON(1, albumURI) + `]}}`,
	}
	h := newHarness(t, p, nil)
	h.press("/")
	typeText(h, "one")
	h.press("enter", "enter")
	require.Len(t, p.sent, 1)
	assert.Equal(t, map[string]any{"uris": []string{"spotify:track:0000000000000000000001"}}, p.sent[0].Body)
}

func TestOpenAlbumAndArtistOfATrack(t *testing.T) {
	p := playing()
	p.queue[0].AlbumURI, p.queue[0].Album = albumURI, "Record"
	p.queue[0].ArtistURIs = []string{artistURI}
	p.pages = map[string]string{
		"album tracks --limit 50 --offset 0 -- " + albumURI: tracksPage(1, 1, false),
		"artist top -- " + artistURI:                        `{"artist": {}, "tracks": []}`,
	}
	h := newHarness(t, p, nil)
	h.press("o")
	assert.Contains(t, h.view(), "Album · Record — Second Artist")
	h.press("esc", "O")
	assert.Contains(t, h.view(), "Artist · Second Artist")
	assert.Equal(t, []string{
		"album tracks --limit 50 --offset 0 -- " + albumURI,
		"artist top -- " + artistURI,
	}, p.reads)
}

func TestPlaylistsPageAsYouScroll(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"playlist list --limit 50 --offset 0":                     `{"items": [{"uri": "` + playlistURI + `", "name": "Mix", "owner": {"display_name": "Me"}}]}`,
		"playlist items --limit 50 --offset 0 -- " + playlistURI:  tracksPage(1, 50, true),
		"playlist items --limit 50 --offset 50 -- " + playlistURI: tracksPage(51, 60, false),
	}
	h := newHarness(t, p, nil)
	h.press("L")
	assert.Contains(t, h.view(), "Your playlists")
	assert.Regexp(t, "Mix +by Me", h.view())
	h.press("L")
	assert.Len(t, h.m.lists, 2, "playlists don't stack")
	h.press("enter")
	tab := h.m.view().current()
	require.Len(t, tab.entries, 50)
	assert.True(t, tab.more)

	h.press("pgdown")
	assert.Len(t, tab.entries, 50, "the next page waits until the end is near")
	h.press("G")
	assert.Len(t, tab.entries, 60)
	assert.False(t, tab.more)
	h.press("G")
	assert.Equal(t, 59, tab.cursor)
	assert.Len(t, p.reads, 3)
	assert.Contains(t, h.view(), "Track 60")

	// A page for an older version of the list is dropped.
	h.send(pageMsg{tab: tab, offset: 10, items: []item{song("Stale", 1)}})
	assert.Len(t, tab.entries, 60)
}

func TestListLoadErrors(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.press("L")
	assert.Contains(t, h.view(), "no page for playlist list")
	h.press("esc")
	assert.Len(t, h.m.lists, 1)
}

func TestAddToQueue(t *testing.T) {
	p := playing()
	p.pages = map[string]string{"album tracks --limit 50 --offset 0 -- " + albumURI: tracksPage(1, 2, false)}
	h := newHarness(t, p, nil)
	openItem(h, item{Type: "album", URI: albumURI, Name: "Record"})
	h.press("j", "a")
	require.Len(t, p.sent, 1)
	assert.Equal(t, "POST /me/player/queue?uri=spotify%3Atrack%3A0000000000000000000002", requestQuery(p.sent[0]))
	assert.Contains(t, h.view(), "Added “Track 2” to the queue")
	h.poll()
	assert.Equal(t, 2, p.queueCalls, "the queue reloads")
}

func TestRemoveFromQueue(t *testing.T) {
	p := playing()
	p.queue = append(p.queue, song("Second", 200))
	h := newHarness(t, p, nil)
	h.hold = true
	h.press("x")
	assert.Equal(t, []string{"Third"}, names(h.m.queueTab().entries), "every occurrence goes at once")
	assert.Contains(t, h.view(), "Removing Second")
	h.release()
	require.Len(t, p.sent, 1)
	assert.Equal(t, "DELETE /me/player/queue?uris=spotify%3Atrack%3Asecond0000000000000000", requestQuery(p.sent[0]))

	p.queue = p.queue[1:2]
	h.poll()
	assert.Equal(t, 2, p.queueCalls)
	assert.Equal(t, []string{"Third"}, names(h.m.queueTab().entries))
}

func TestFailedQueueRemovalShowsTheQueueAgain(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	p.sendErr = errors.New("not in the upcoming queue; check 'spotplay queue'")
	h.press("x")
	assert.Contains(t, h.view(), "not in the upcoming queue")
	h.poll()
	assert.Equal(t, []string{"Second", "Third"}, names(h.m.queueTab().entries))
}

func TestQueueReadDuringAWriteIsDropped(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	h.send(queueMsg{gen: h.m.writeGen - 1, uri: h.m.currentURI(), items: []item{song("Stale", 1)}})
	assert.Equal(t, []string{"Second", "Third"}, names(h.m.queueTab().entries))
}

func TestRemoveFromPlaylistAsksFirst(t *testing.T) {
	p := playing()
	p.pages = map[string]string{"playlist items --limit 50 --offset 0 -- " + playlistURI: tracksPage(1, 3, false)}
	h := newHarness(t, p, nil)
	openItem(h, item{Type: "playlist", URI: playlistURI, Name: "Mix"})
	h.press("j", "x")
	assert.Contains(t, h.view(), "Remove “Track 2” from “Mix”? y/n")
	assert.Contains(t, h.view(), "y remove")
	h.press("n")
	assert.Empty(t, p.sent)
	assert.Nil(t, h.m.confirm)
	assert.Equal(t, overlayNone, h.m.overlay)
	assert.Equal(t, "Song Title", h.m.playback.Item.Name, "n answered the prompt and didn't skip")

	h.press("x", "y")
	require.Len(t, p.sent, 1)
	r := p.sent[0]
	assert.Equal(t, "DELETE", r.Method)
	assert.Equal(t, "/playlists/37i9dQZF1DXcBWIGoYBM5M/items", r.Path)
	body, err := json.Marshal(r.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items": [{"uri": "spotify:track:0000000000000000000002"}]}`, string(body))
	assert.Equal(t, []string{"Track 1", "Track 3"}, names(h.m.view().current().entries))
	assert.Contains(t, h.view(), "Removed “Track 2” from “Mix”")

	p.sendErr = errors.New("Spotify catalog HTTP 403")
	h.press("x", "y")
	assert.Equal(t, []string{"Track 1", "Track 3"}, names(h.m.view().current().entries), "kept when Spotify refuses")
	assert.Contains(t, h.view(), "HTTP 403")
}

func TestRemoveOnlyFromQueueOrPlaylist(t *testing.T) {
	p := playing()
	p.pages = map[string]string{"album tracks --limit 50 --offset 0 -- " + albumURI: tracksPage(1, 1, false)}
	h := newHarness(t, p, nil)
	openItem(h, item{Type: "album", URI: albumURI, Name: "Record"})
	h.press("x")
	assert.Empty(t, p.sent)
	assert.Contains(t, h.view(), "Only tracks in the queue or a playlist can be removed")
}

func TestQueueCursorFollowsItsTrack(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	h.press("j")
	assert.Equal(t, "Third", selectedName(h))
	p.queue = []item{song("New", 1), song("Second", 200), song("Third", 61)}
	h.send(tea.KeyPressMsg{Code: 'R', Text: "R"})
	assert.Equal(t, "Third", selectedName(h))
	h.press("enter")
	assert.Empty(t, p.sent, "Spotify can't jump ahead in the queue")
	assert.Contains(t, h.view(), "press n to skip")
}

func TestListScrollsWithTheCursor(t *testing.T) {
	p := playing()
	p.pages = map[string]string{"album tracks --limit 50 --offset 0 -- " + albumURI: tracksPage(1, 40, false)}
	h := newHarness(t, p, nil)
	openItem(h, item{Type: "album", URI: albumURI, Name: "Record"})
	rows := h.m.listRows()
	require.Less(t, rows, 40)
	h.press("G")
	view := h.view()
	assert.Contains(t, view, "› 40  Track 40")
	assert.NotContains(t, view, "Track 1  ")
	h.press("g")
	assert.Contains(t, h.view(), "Track 1  ")

	// u and d move half a page, as in vim.
	half := rows / 2
	h.press("d")
	assert.Equal(t, half, h.m.view().current().cursor)
	h.press("d", "d")
	assert.Equal(t, 3*half, h.m.view().current().cursor)
	h.press("u")
	assert.Equal(t, 2*half, h.m.view().current().cursor)
	assert.Equal(t, overlayNone, h.m.overlay, "d no longer opens the devices")
	assert.Len(t, strings.Split(h.m.View().Content, "\n"), 32)
}

// openItem opens an album, artist or playlist as if chosen from a list.
func openItem(h *harness, it item) {
	h.t.Helper()
	next, cmd := h.m.open(newItemView(it))
	h.m = next.(model)
	h.run(cmd)
}

func names(items []item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

func selectedName(h *harness) string {
	it, _ := h.m.view().current().selected()
	return it.Name
}
