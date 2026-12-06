package tui

import (
	"slices"
	"strconv"
)

type listKind int

const (
	listQueue listKind = iota
	listSearch
	listPlaylists
	listPlaylist
	listAlbum
	listArtist
	listShow
)

// listView is one screen of the browser: the queue, search results, your
// playlists, or the contents of an album, artist or playlist. Some have tabs,
// such as the search result types.
type listView struct {
	kind  listKind
	title string
	// uri is the album, artist or playlist shown; its tracks play in it.
	uri  string
	term string // search terms
	tabs []*listTab
	tab  int
}

type listTab struct {
	name    string
	source  source
	entries []item
	cursor  int
	top     int // first row on screen
	more    bool
	loading bool
	loaded  bool
	err     string
}

// source is the command that lists a tab's entries, page by page.
type source struct {
	args  []string // command and flags
	arg   string   // positional argument, passed after "--"
	limit int      // page size; 0 for commands that return everything at once
}

func (s source) command(offset int) []string {
	args := slices.Clone(s.args)
	if s.limit > 0 {
		args = append(args, "--limit", strconv.Itoa(s.limit), "--offset", strconv.Itoa(offset))
	}
	if s.arg != "" {
		args = append(args, "--", s.arg)
	}
	return args
}

// searchKinds are the search tabs, in order.
var searchKinds = []struct{ kind, name string }{
	{"track", "Songs"},
	{"artist", "Artists"},
	{"album", "Albums"},
	{"playlist", "Playlists"},
	{"show", "Podcasts"},
	{"episode", "Episodes"},
}

// searchLimit is the most results one search request returns.
const searchLimit = 10

// browsePage is the page size of other lists.
const browsePage = 50

func newQueueView() *listView {
	return &listView{kind: listQueue, title: "Up next", tabs: []*listTab{{name: "Up next", loaded: true}}}
}

func newSearchView(term string, tab int) *listView {
	v := &listView{kind: listSearch, title: "Search “" + term + "”", term: term, tab: tab}
	for _, k := range searchKinds {
		v.tabs = append(v.tabs, &listTab{
			name:   k.name,
			source: source{args: []string{"search", "--type", k.kind}, arg: term, limit: searchLimit},
		})
	}
	return v
}

func newPlaylistsView() *listView {
	return &listView{kind: listPlaylists, title: "Your playlists", tabs: []*listTab{{
		name:   "Playlists",
		source: source{args: []string{"playlist", "list"}, limit: browsePage},
	}}}
}

// newItemView opens an album, artist or playlist, or returns nil for tracks.
func newItemView(it item) *listView {
	switch it.Type {
	case "album":
		title := "Album · " + it.Name
		if len(it.Artists) > 0 {
			title += " — " + it.Artists[0]
		}
		return &listView{kind: listAlbum, title: title, uri: it.URI, tabs: []*listTab{{
			name:   "Tracks",
			source: source{args: []string{"album", "tracks"}, arg: it.URI, limit: browsePage},
		}}}
	case "playlist":
		return &listView{kind: listPlaylist, title: "Playlist · " + it.Name, uri: it.URI, tabs: []*listTab{{
			name:   "Tracks",
			source: source{args: []string{"playlist", "items"}, arg: it.URI, limit: browsePage},
		}}}
	case "show":
		return &listView{kind: listShow, title: "Podcast · " + it.Name, uri: it.URI, tabs: []*listTab{{
			name:   "Episodes",
			source: source{args: []string{"show", "episodes"}, arg: it.URI, limit: browsePage},
		}}}
	case "artist":
		return &listView{kind: listArtist, title: "Artist · " + it.Name, uri: it.URI, tabs: []*listTab{
			{name: "Popular", source: source{args: []string{"artist", "top"}, arg: it.URI}},
			{name: "Albums", source: source{args: []string{"artist", "albums"}, arg: it.URI, limit: browsePage}},
		}}
	}
	return nil
}

func (v *listView) current() *listTab {
	return v.tabs[v.tab]
}

func (t *listTab) selected() (item, bool) {
	if t.cursor < 0 || t.cursor >= len(t.entries) {
		return item{}, false
	}
	return t.entries[t.cursor], true
}

// move moves the cursor by delta rows, keeping it on an entry.
func (t *listTab) move(delta int) {
	t.cursor = max(0, min(len(t.entries)-1, t.cursor+delta))
}

// scroll keeps the cursor within rows lines of the screen.
func (t *listTab) scroll(rows int) {
	rows = max(1, rows)
	switch {
	case t.cursor < t.top:
		t.top = t.cursor
	case t.cursor >= t.top+rows:
		t.top = t.cursor - rows + 1
	}
	t.top = max(0, min(t.top, len(t.entries)-rows))
}

// setEntries replaces the entries, keeping the cursor on the same item.
func (t *listTab) setEntries(items []item) {
	selected, ok := t.selected()
	t.entries = items
	if ok {
		if i := slices.IndexFunc(items, func(it item) bool { return it.URI == selected.URI }); i >= 0 {
			t.cursor = i
		}
	}
	t.move(0)
}

// remove drops every entry with uri, as Spotify does.
func (t *listTab) remove(uri string) {
	t.entries = slices.DeleteFunc(slices.Clone(t.entries), func(it item) bool { return it.URI == uri })
	t.move(0)
}

// wantsMore reports whether the cursor is near the end of a list with more
// pages, so the next page should load.
func (t *listTab) wantsMore() bool {
	return t.more && !t.loading && t.cursor >= len(t.entries)-5
}

// playsInContext reports whether tracks chosen from v keep playing the rest of
// it. Podcast episodes play on their own.
func (v *listView) playsInContext() bool {
	return v.uri != "" && v.kind != listShow
}

func playable(it item) bool {
	return it.Type == "track" || it.Type == "episode"
}
