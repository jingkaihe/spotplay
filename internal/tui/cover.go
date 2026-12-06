package tui

import (
	"context"
	"sync"

	tea "charm.land/bubbletea/v2"

	"spotplay/internal/tui/termimage"
)

// coverArt shows the current item's artwork with the terminal's inline image
// protocol. Kitty and Ghostty draw Unicode placeholder cells in the view; for
// iTerm2 the cells are blanked and termimage.Output draws over them.
//
// The model holds a pointer, and the mutex guards what the Output's goroutine
// reads while encoding iTerm2 images.
type coverArt struct {
	mu       sync.Mutex
	protocol termimage.Protocol
	output   *termimage.Output
	ids      *termimage.IDAllocator
	cell     termimage.CellSize
	pending  bool // awaiting the terminal's XTVERSION reply

	url     string // artwork of the current item
	picture *termimage.Picture
	err     error
	loading bool

	// The box the view reserves, and the rendition being made for it.
	cols, rows int
	rendering  bool

	id        uint32
	rendition *termimage.Rendition
	lines     []string
}

type coverLoadedMsg struct {
	url     string
	picture *termimage.Picture
	err     error
}

type coverRenderedMsg struct {
	url        string
	cols, rows int
	rendition  *termimage.Rendition
	err        error
}

func newCoverArt(protocol termimage.Protocol, output *termimage.Output, cell termimage.CellSize) *coverArt {
	c := &coverArt{output: output, cell: cell}
	if protocol == termimage.None {
		c.pending = output != nil
	} else {
		c.enableLocked(protocol)
	}
	return c
}

func (c *coverArt) enableLocked(protocol termimage.Protocol) {
	c.protocol = protocol
	c.ids = termimage.NewIDAllocator(protocol)
	c.output.SetProtocol(protocol)
}

func (c *coverArt) enabled() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.protocol != termimage.None && c.output != nil
}

func (c *coverArt) awaitingTerminalVersion() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending
}

// terminalVersion enables images for a terminal identified by its XTVERSION
// reply, which survives SSH, and reports whether it did.
func (c *coverArt) terminalVersion(name string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	protocol := termimage.FromTerminalVersion(name)
	if !c.pending || protocol == termimage.None {
		c.pending = false
		return false
	}
	c.pending = false
	c.enableLocked(protocol)
	return true
}

// refreshCellSize follows font size changes, which resize the terminal.
func (c *coverArt) refreshCellSize() {
	if c == nil || c.output == nil {
		return
	}
	if cell, ok := termimage.QueryCellSize(c.output.Fd()); ok {
		c.mu.Lock()
		c.cell = cell
		c.mu.Unlock()
	}
}

func (c *coverArt) cellSize() termimage.CellSize {
	if c == nil {
		return termimage.DefaultCellSize
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cell
}

// sync starts whatever work shows url in a cols x rows box: a download when
// the artwork changes, and a rendition when the box does.
func (c *coverArt) sync(ctx context.Context, p player, url string, cols, rows int) tea.Cmd {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.protocol == termimage.None || c.output == nil {
		return nil
	}
	if url != c.url {
		c.releaseLocked()
		c.url, c.picture, c.err, c.loading, c.rendering = url, nil, nil, false, false
	}
	if c.url == "" || c.err != nil {
		return nil
	}
	if c.picture == nil {
		if c.loading {
			return nil
		}
		c.loading = true
		return fetchCover(ctx, p, c.url)
	}
	cols, rows = termimage.Fit(c.picture.Width, c.picture.Height, cols, rows, c.cell)
	if cols == c.cols && rows == c.rows && (c.rendering || c.rendition != nil) {
		return nil
	}
	c.cols, c.rows, c.rendering = cols, rows, cols > 0
	if cols == 0 {
		return nil // Hidden in a small terminal.
	}
	return renderCover(c.url, c.picture, cols, rows, c.cell)
}

func fetchCover(ctx context.Context, p player, url string) tea.Cmd {
	return func() tea.Msg {
		data, err := p.Cover(ctx, url)
		var picture *termimage.Picture
		if err == nil {
			picture, err = termimage.Decode(data)
		}
		return coverLoadedMsg{url: url, picture: picture, err: err}
	}
}

func renderCover(url string, picture *termimage.Picture, cols, rows int, cell termimage.CellSize) tea.Cmd {
	return func() tea.Msg {
		rendition, err := termimage.Render(picture, cols, rows, cell)
		return coverRenderedMsg{url: url, cols: cols, rows: rows, rendition: rendition, err: err}
	}
}

func (c *coverArt) loaded(msg coverLoadedMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if msg.url != c.url {
		return // The track changed while downloading.
	}
	c.loading, c.picture, c.err = false, msg.picture, msg.err
}

func (c *coverArt) rendered(msg coverRenderedMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if msg.url != c.url || msg.cols != c.cols || msg.rows != c.rows || !c.rendering {
		return // Superseded by another track or box size.
	}
	c.rendering = false
	if msg.err != nil {
		c.err = msg.err
		return
	}
	c.releaseLocked()
	c.id = c.ids.Next()
	c.rendition = msg.rendition
	c.lines = make([]string, msg.rows)
	for row := range c.lines {
		c.lines[row] = termimage.PlaceholderLine(c.protocol, c.id, row, msg.cols)
	}
	if c.protocol == termimage.Kitty {
		png := c.rendition.PNG
		c.output.Upload(c.id, termimage.KittyUpload(c.id, png, msg.cols, msg.rows))
	}
}

// releaseLocked frees the shown image, whose ID is never reused.
func (c *coverArt) releaseLocked() {
	if c.id != 0 {
		c.output.Release(c.id)
	}
	c.id, c.rendition, c.lines = 0, nil, nil
}

// view returns the placeholder rows of the current artwork, or nil while it
// loads or when it is unavailable.
func (c *coverArt) view() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lines
}

func (c *coverArt) failed() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// compose finds the artwork in a rendered frame. For iTerm2 it blanks the
// placeholders and hands their positions to the output, which draws the
// image over them once the frame settles.
func (c *coverArt) compose(content string, height int) string {
	if c == nil {
		return content
	}
	c.mu.Lock()
	protocol, output := c.protocol, c.output
	c.mu.Unlock()
	if protocol == termimage.None || output == nil {
		return content
	}
	content, frame := termimage.ComposeFrame(protocol, content, height, c.imageCols)
	if protocol == termimage.ITerm2 {
		output.Present(frame.Signature, frame.Placements, c.encodeITerm2)
	}
	return content
}

func (c *coverArt) imageCols(id uint32) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == c.id && c.rendition != nil {
		return c.rendition.Cols
	}
	return 0
}

// encodeITerm2 returns the command that draws a placement's rows at the cursor.
func (c *coverArt) encodeITerm2(placement termimage.Placement) string {
	c.mu.Lock()
	rendition := c.rendition
	if placement.ID != c.id {
		rendition = nil
	}
	c.mu.Unlock()
	if rendition == nil {
		return ""
	}
	data, err := rendition.Slice(placement.FirstRow, placement.Rows)
	if err != nil {
		return ""
	}
	return termimage.ITerm2Image(data, placement.Cols, placement.Rows)
}

// coverURL picks the largest artwork; the view scales it to the box.
func coverURL(it *item) string {
	if it == nil || len(it.Images) == 0 {
		return ""
	}
	best := it.Images[0]
	for _, img := range it.Images[1:] {
		if img.Width > best.Width {
			best = img
		}
	}
	return best.URL
}
