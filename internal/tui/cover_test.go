package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/tui/termimage"
)

func newTestCover(t *testing.T, protocol termimage.Protocol) (*coverArt, *termimage.Output) {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	output := termimage.NewOutput(file, protocol)
	t.Cleanup(func() { _ = output.Close() })
	return newCoverArt(protocol, output, termimage.CellSize{Width: 10, Height: 20}), output
}

func TestKittyCoverArt(t *testing.T) {
	cover, output := newTestCover(t, termimage.Kitty)
	p := playing()
	p.cover = testPNG(t, 640, 640) // Renditions are never enlarged.
	h := newHarness(t, p, cover)

	require.Equal(t, 1, p.coverCalls)
	cols, rows := h.m.coverBox()
	require.Equal(t, 20, cols)
	require.Equal(t, 10, rows)
	first := cover.id
	require.NotZero(t, first)
	assert.True(t, output.Uploaded(first))
	content := h.m.View().Content
	for row := range rows {
		assert.Contains(t, content, termimage.PlaceholderLine(termimage.Kitty, first, row, cols))
	}

	h.poll()
	assert.Equal(t, 1, p.coverCalls, "the same artwork is not downloaded again")
	assert.Equal(t, first, cover.id)

	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	cols, rows = h.m.coverBox()
	assert.Equal(t, 28, cols)
	assert.Equal(t, 14, rows)
	assert.NotEqual(t, first, cover.id, "a new box gets a new rendition")
	assert.False(t, output.Uploaded(first), "the old rendition is freed")
	assert.Equal(t, 1, p.coverCalls)

	shown := cover.id
	h.press("n")
	assert.False(t, output.Uploaded(shown), "the next track frees the old artwork")
	assert.Equal(t, 2, p.coverCalls)
	assert.True(t, output.Uploaded(cover.id))

	h.send(tea.WindowSizeMsg{Width: 50, Height: 30})
	cols, _ = h.m.coverBox()
	assert.Zero(t, cols, "narrow terminals hide the artwork")
	assert.NotContains(t, h.m.View().Content, string(kitty.Placeholder))
}

func TestCoverArtFallsBackToAFrame(t *testing.T) {
	cover, _ := newTestCover(t, termimage.Kitty)
	p := playing()
	p.cover = []byte("not an image")
	h := newHarness(t, p, cover)
	require.Error(t, cover.failed())
	view := h.view()
	assert.Contains(t, view, "╭")
	assert.Contains(t, view, "♪")
	assert.NotContains(t, view, string(kitty.Placeholder))
}

func TestITerm2CoverArtIsDrawnOverBlankCells(t *testing.T) {
	cover, _ := newTestCover(t, termimage.ITerm2)
	p := playing()
	p.cover = testPNG(t, 200, 200)
	h := newHarness(t, p, cover)
	require.NotZero(t, cover.id)
	content := h.m.View().Content
	assert.NotContains(t, content, string(kitty.Placeholder))
	lines := strings.Split(content, "\n")
	assert.True(t, strings.HasPrefix(ansi.Strip(lines[2]), strings.Repeat(" ", 21)), "placeholders are blanked: %q", lines[2])
	assert.NotEmpty(t, cover.encodeITerm2(termimage.Placement{ID: cover.id, Rows: 10, Cols: 20}))
	assert.Empty(t, cover.encodeITerm2(termimage.Placement{ID: cover.id + 1, Rows: 10, Cols: 20}))
}

func TestTerminalVersionEnablesCoverArt(t *testing.T) {
	cover, _ := newTestCover(t, termimage.None)
	p := playing()
	p.cover = testPNG(t, 200, 200)
	h := newHarness(t, p, cover)
	require.True(t, cover.awaitingTerminalVersion())
	require.False(t, cover.enabled())
	cols, _ := h.m.coverBox()
	require.Zero(t, cols)

	h.send(tea.TerminalVersionMsg{Name: "ghostty 1.2.3"})
	assert.True(t, cover.enabled())
	assert.Equal(t, 1, p.coverCalls)
	assert.Contains(t, h.m.View().Content, string(kitty.Placeholder))

	other, _ := newTestCover(t, termimage.None)
	h = newHarness(t, playing(), other)
	h.send(tea.TerminalVersionMsg{Name: "xterm(390)"})
	assert.False(t, other.enabled())
	assert.False(t, other.awaitingTerminalVersion())
}

func TestEnableImagesRespectsSettings(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	require.NoError(t, err)
	defer file.Close()
	env := map[string]string{"TERM": "xterm-kitty"}
	getenv := func(key string) string { return env[key] }

	cover, output := enableImages(file, termimage.SettingAuto, colorprofile.TrueColor, getenv)
	require.NotNil(t, output)
	assert.True(t, cover.enabled())

	cover, output = enableImages(file, termimage.SettingNone, colorprofile.TrueColor, getenv)
	assert.Nil(t, output)
	assert.False(t, cover.enabled())

	env["TMUX"] = "/tmp/tmux-1000/default"
	cover, output = enableImages(file, termimage.SettingAuto, colorprofile.TrueColor, getenv)
	require.NotNil(t, output, "auto keeps the output to ask the terminal")
	assert.False(t, cover.enabled())
	assert.True(t, cover.awaitingTerminalVersion())

	cover, output = enableImages(file, termimage.SettingITerm2, colorprofile.TrueColor, getenv)
	require.NotNil(t, output, "an explicit protocol overrides detection")
	assert.True(t, cover.enabled())

	// NO_COLOR and pipes report no colors, which the placeholders need.
	cover, output = enableImages(file, termimage.SettingKitty, colorprofile.NoTTY, getenv)
	assert.Nil(t, output)
	assert.False(t, cover.enabled())
}
