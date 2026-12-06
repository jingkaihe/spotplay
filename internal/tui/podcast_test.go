package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const showURI = "spotify:show:79CkJF3UJTHFV8Dse3Oy0P"

func episodeJSON(n int) string {
	return fmt.Sprintf(`{"uri": "spotify:episode:%022d", "type": "episode", "name": "Episode %d",
		"duration_ms": 3600000, "release_date": "2026-12-0%d",
		"show": {"uri": %q, "name": "Huberman Lab", "publisher": "Scicomm Media"}}`, n, n, n, showURI)
}

func TestParsePodcastsAndEpisodes(t *testing.T) {
	items, _, err := parsePage([]byte(`{"shows": {"items": [
		{"uri": "` + showURI + `", "type": "show", "name": "Huberman Lab", "publisher": "Scicomm Media"},
		{"uri": "spotify:show:noPublisher", "type": "show", "name": "Quiet"}
	]}}`))
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "show", items[0].Type)
	assert.Equal(t, []string{"Scicomm Media"}, items[0].Artists)
	assert.Equal(t, "Podcast", items[0].Detail)
	assert.Empty(t, items[1].Artists)

	items, _, err = parsePage([]byte(`{"items": [` + episodeJSON(3) + `]}`))
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, []string{"Huberman Lab"}, items[0].Artists)
	assert.Equal(t, showURI, items[0].ShowURI)
	assert.Equal(t, "2026-12-03", items[0].Released)
	assert.Equal(t, "3 Dec 2026", releaseDate(items[0].Released))
	assert.Equal(t, "Dec 2026", releaseDate("Dec 2026"), "unknown formats are shown as they are")
}

func TestSearchPodcastsAndPlayAnEpisode(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"search --type show --limit 10 --offset 0 -- huberman": `{"shows": {"items": [
			{"uri": "` + showURI + `", "type": "show", "name": "Huberman Lab", "publisher": "Scicomm Media"}
		]}}`,
		"show episodes --limit 50 --offset 0 -- " + showURI: `{"items": [` + episodeJSON(3) + "," + episodeJSON(2) + `], "next": false}`,
	}
	h := newHarness(t, p, nil)
	h.press("/")
	typeText(h, "huberman")
	h.press("shift+tab", "shift+tab", "enter")
	assert.Contains(t, h.view(), "Podcasts")
	assert.Regexp(t, "Huberman Lab  Scicomm Media +Podcast", h.view())

	h.press("enter")
	view := h.view()
	assert.Contains(t, view, "Podcast · Huberman Lab")
	assert.Regexp(t, "Episode 3  3 Dec 2026 +1:00:00", view)
	assert.Regexp(t, "Episode 2  2 Dec 2026", view)

	h.press("j", "enter")
	require.Len(t, p.sent, 1)
	assert.Equal(t, map[string]any{"uris": []string{"spotify:episode:0000000000000000000002"}}, p.sent[0].Body,
		"episodes play on their own")
	assert.Equal(t, "Episode 2", h.m.playback.Item.Name)

	h.press("a")
	require.Len(t, p.sent, 2)
	assert.Equal(t, "POST /me/player/queue?uri=spotify%3Aepisode%3A0000000000000000000002", requestQuery(p.sent[1]))

	h.press("o")
	assert.Len(t, h.m.lists, 3, "o doesn't reopen the podcast being browsed")
}

func TestOpenAnEpisodesPodcast(t *testing.T) {
	p := playing()
	p.pages = map[string]string{
		"search --type episode --limit 10 --offset 0 -- sleep": `{"episodes": {"items": [` + episodeJSON(1) + `]}}`,
		"show episodes --limit 50 --offset 0 -- " + showURI:    `{"items": []}`,
	}
	h := newHarness(t, p, nil)
	h.press("/")
	typeText(h, "sleep")
	h.press("shift+tab", "enter")
	assert.Regexp(t, "Episode 1  Huberman Lab · 1 Dec 2026 +1:00:00", h.view())
	h.press("o")
	assert.Contains(t, h.view(), "Podcast · Huberman Lab")
	assert.Contains(t, h.view(), "Nothing here")
}

func TestTabsFitNarrowTerminals(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.press("/")
	typeText(h, "x")
	h.press("shift+tab")
	assert.Contains(t, h.view(), "Songs · Artists · Albums · Playlists · Podcasts · Episodes")
	h.send(tea.WindowSizeMsg{Width: 60, Height: 32})
	view := h.view()
	assert.Contains(t, view, "Episodes 6/6")
	assert.NotContains(t, view, "Songs")
	for _, line := range strings.Split(h.m.View().Content, "\n") {
		assert.LessOrEqual(t, ansi.StringWidth(line), 60)
	}
}
