package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"spotplay/internal/tui/termimage"
)

const (
	minWidth  = 40
	minHeight = 12
	// The cover needs room for itself and a readable column of text.
	coverMinWidth = 60
	coverMinRows  = 5
	coverMaxRows  = 14
	margin        = 1
	gap           = 3
)

func (m model) View() tea.View {
	content := m.cover.compose(m.render(), m.height)
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = m.windowTitle()
	view.ForegroundColor = m.palette.fg
	return view
}

func (m model) windowTitle() string {
	if m.playback == nil || m.playback.Item == nil {
		return "spotplay"
	}
	title := m.playback.Item.Name
	if len(m.playback.Item.Artists) > 0 {
		title += " · " + m.playback.Item.Artists[0]
	}
	return "spotplay: " + title
}

// coverBox is the cell box reserved for the artwork, or 0x0 when the terminal
// can't show images or is too small.
func (m model) coverBox() (cols, rows int) {
	if !m.cover.enabled() || m.width < coverMinWidth {
		return 0, 0
	}
	maxRows := min(coverMaxRows, (m.height-12)/2)
	if maxRows < coverMinRows {
		return 0, 0
	}
	// Spotify artwork is square; reserve a square box.
	return termimage.Fit(640, 640, m.width/3, maxRows, m.cover.cellSize())
}

func (m model) render() string {
	if m.width < minWidth || m.height < minHeight {
		text := m.styles.muted.Render(fmt.Sprintf("Make the terminal at least %d×%d", minWidth, minHeight))
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, text)
	}
	width := m.width - 2*margin
	var lines []string
	lines = append(lines, m.header(width), "")
	lines = append(lines, m.nowPlaying(width)...)
	lines = append(lines, "", m.progressBar(width), "")
	footer := []string{m.messageLine(width), m.helpLine(width)}
	lines = append(lines, m.pane(width, m.height-len(lines)-len(footer))...)
	lines = append(lines, footer...)

	pad := strings.Repeat(" ", margin)
	for i, line := range lines {
		lines[i] = pad + ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}

func (m model) header(width int) string {
	left := m.styles.brand.Render("♫ spotplay")
	right := ""
	if pb := m.playback; pb != nil && pb.Device.Name != "" {
		right = m.styles.muted.Render("on ") + m.styles.base.Render(pb.Device.Name)
		if pb.Device.Volume >= 0 {
			right += m.styles.faint.Render(fmt.Sprintf("  vol %d%%", pb.Device.Volume))
		}
	}
	return spread(left, right, width)
}

// spread places left and right at either end of a line, dropping right when
// both don't fit.
func spread(left, right string, width int) string {
	space := width - lipgloss.Width(left) - lipgloss.Width(right)
	if right == "" || space < 2 {
		return left
	}
	return left + strings.Repeat(" ", space) + right
}

func (m model) nowPlaying(width int) []string {
	cols, rows := m.coverBox()
	textWidth := width
	if cols > 0 {
		textWidth -= cols + gap
	}
	info := m.infoLines(textWidth)
	height := max(rows, len(info))
	top := (height - len(info)) / 2

	art := m.coverLines(cols, rows)
	lines := make([]string, height)
	for i := range lines {
		text := ""
		if j := i - top; j >= 0 && j < len(info) {
			text = ansi.Truncate(info[j], textWidth, "…")
		}
		if cols == 0 {
			lines[i] = text
			continue
		}
		cell := strings.Repeat(" ", cols)
		if i < len(art) {
			cell = art[i]
		}
		lines[i] = cell + strings.Repeat(" ", gap) + text
	}
	return lines
}

// coverLines returns rows of exactly cols cells: the artwork, or a frame while
// it loads or when the item has none.
func (m model) coverLines(cols, rows int) []string {
	if cols == 0 {
		return nil
	}
	lines := make([]string, rows)
	if art := m.cover.view(); len(art) > 0 {
		// A non-square image is narrower or shorter than the box.
		artCols := 0
		if rows := len(art); rows > 0 {
			artCols = ansi.StringWidth(art[0])
		}
		for i := range lines {
			lines[i] = strings.Repeat(" ", cols)
			if i < len(art) {
				lines[i] = art[i] + strings.Repeat(" ", max(0, cols-artCols))
			}
		}
		return lines
	}
	frame := m.styles.artBox
	note := " "
	if m.playback != nil && m.playback.Item != nil {
		note = "♪"
	}
	for i := range lines {
		switch {
		case i == 0:
			lines[i] = frame.Render("╭" + strings.Repeat("─", cols-2) + "╮")
		case i == rows-1:
			lines[i] = frame.Render("╰" + strings.Repeat("─", cols-2) + "╯")
		case i == rows/2:
			left := (cols - 3) / 2
			lines[i] = frame.Render("│"+strings.Repeat(" ", left)) +
				m.styles.faint.Render(note) +
				frame.Render(strings.Repeat(" ", cols-3-left)+"│")
		default:
			lines[i] = frame.Render("│" + strings.Repeat(" ", cols-2) + "│")
		}
	}
	return lines
}

func (m model) infoLines(width int) []string {
	s := m.styles
	if !m.loaded {
		if m.message != "" && m.messageKind == messageError {
			return []string{s.title.Render("Can't reach Spotify"), s.muted.Render("Retrying shortly…")}
		}
		return []string{s.muted.Render("Connecting to Spotify…")}
	}
	pb := m.playback
	if pb == nil || pb.Item == nil {
		return []string{
			s.title.Render("Nothing playing"),
			s.muted.Render("Start Spotify on a device, or press d to choose one."),
		}
	}
	it := pb.Item
	name := it.Name
	if name == "" {
		name = it.URI
	}
	lines := []string{
		s.title.Render(name),
		s.artist.Render(strings.Join(it.Artists, ", ")),
		s.album.Render(it.Album),
		"",
	}

	state := s.paused.Render("⏸ Paused")
	if pb.Playing {
		state = s.playing.Render("▶ Playing")
	}
	lines = append(lines, state)

	flag := func(label string, on bool, value string) string {
		if on {
			return s.on.Render(label + " " + value)
		}
		return s.faint.Render(label + " " + value)
	}
	shuffle := "off"
	if pb.Shuffle {
		shuffle = "on"
	}
	separator := s.faint.Render(" · ")
	lines = append(lines,
		flag("shuffle", pb.Shuffle, shuffle)+separator+flag("repeat", pb.Repeat != "off", repeatLabel(pb.Repeat)),
	)
	return lines
}

func (m model) progressBar(width int) string {
	pb := m.playback
	if pb == nil || pb.Item == nil {
		return m.styles.barLeft.Render(strings.Repeat("─", width))
	}
	position, duration := m.progress(), pb.Item.Duration
	elapsed := m.styles.muted.Render(clock(position))
	total := m.styles.faint.Render(clock(duration))
	barWidth := width - lipgloss.Width(elapsed) - lipgloss.Width(total) - 2
	if barWidth < 4 {
		return elapsed + " / " + total
	}
	done := 0
	if duration > 0 {
		done = int(math.Round(float64(barWidth) * float64(position) / float64(duration)))
		done = max(0, min(barWidth, done))
	}
	bar := m.styles.barDone.Render(strings.Repeat("━", done)) +
		m.styles.barLeft.Render(strings.Repeat("─", barWidth-done))
	return elapsed + " " + bar + " " + total
}

func clock(d time.Duration) string {
	seconds := int(d / time.Second)
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// pane fills the space under the progress bar with the queue, the device
// picker or the key help.
func (m model) pane(width, height int) []string {
	var lines []string
	switch m.overlay {
	case overlayDevices:
		lines = m.deviceLines(width, height)
	case overlayHelp:
		lines = append([]string{m.styles.heading.Render("Keys")},
			strings.Split(m.help.FullHelpView(m.keys.FullHelp()), "\n")...)
	default:
		lines = m.queueLines(width, height)
	}
	if len(lines) > height {
		lines = lines[:max(0, height)]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

func (m model) queueLines(width, height int) []string {
	s := m.styles
	lines := []string{s.heading.Render("Up next")}
	switch {
	case m.currentURI() == "":
		return lines
	case len(m.queue) == 0 && (m.queueBusy || m.queueFor != m.currentURI()):
		return append(lines, s.faint.Render("Loading…"))
	case len(m.queue) == 0:
		return append(lines, s.faint.Render("Nothing queued"))
	}
	room := height - 1
	shown := m.queue
	if len(shown) > room {
		shown = shown[:max(0, room-1)]
	}
	numberWidth := len(fmt.Sprint(len(shown)))
	for i, it := range shown {
		number := s.faint.Render(fmt.Sprintf("%*d  ", numberWidth, i+1))
		length := ""
		if it.Duration > 0 {
			length = s.faint.Render(clock(it.Duration))
		}
		name := it.Name
		if name == "" {
			name = it.URI
		}
		title := s.base.Render(name)
		if len(it.Artists) > 0 {
			title += s.muted.Render("  " + strings.Join(it.Artists, ", "))
		}
		space := width - lipgloss.Width(number) - lipgloss.Width(length) - 2
		lines = append(lines, number+spread(ansi.Truncate(title, max(1, space), "…"), length, space+2+lipgloss.Width(length)))
	}
	if more := len(m.queue) - len(shown); more > 0 {
		lines = append(lines, s.faint.Render(fmt.Sprintf("… and %d more", more)))
	}
	return lines
}

func (m model) deviceLines(width, height int) []string {
	s := m.styles
	lines := []string{s.heading.Render("Devices") + s.faint.Render("  enter to play here · esc to close")}
	switch {
	case m.devicesBusy && len(m.devices) == 0:
		return append(lines, s.faint.Render("Looking for devices…"))
	case len(m.devices) == 0:
		return append(lines, s.muted.Render("No devices. Open Spotify on a phone, computer or speaker."))
	}
	first := max(0, m.deviceCursor-(height-2))
	for i := first; i < len(m.devices) && len(lines) < height; i++ {
		d := m.devices[i]
		marker := "  "
		if d.Active {
			marker = "● "
		}
		detail := d.Type
		if d.Volume >= 0 {
			detail += fmt.Sprintf(" · %d%%", d.Volume)
		}
		if d.Restricted {
			detail += " · can't be controlled"
		}
		if i == m.deviceCursor {
			row := ansi.Truncate("› "+marker+d.Name+"  "+detail, width, "…")
			lines = append(lines, s.selected.Render(row+strings.Repeat(" ", max(0, width-ansi.StringWidth(row)))))
			continue
		}
		name := s.base.Render(d.Name)
		if d.Active {
			marker = s.playing.Render(marker)
		}
		lines = append(lines, "  "+marker+name+"  "+s.faint.Render(detail))
	}
	return lines
}

func (m model) messageLine(width int) string {
	now := m.now()
	switch {
	case m.cooldownUntil.After(now):
		wait := int(math.Ceil(m.cooldownUntil.Sub(now).Seconds()))
		return m.styles.notice.Render(fmt.Sprintf("Spotify rate limit: updates resume in %ds", wait))
	case m.message != "" && now.Sub(m.messageAt) < messageTTL:
		style := m.styles.muted
		switch m.messageKind {
		case messageError:
			style = m.styles.err
		case messageNotice:
			style = m.styles.notice
		}
		return style.Render(ansi.Truncate(m.message, width, "…"))
	case len(m.writes) > 0:
		return m.styles.muted.Render(m.writes[0].label + "…")
	}
	return ""
}

func (m model) helpLine(width int) string {
	m.help.SetWidth(width)
	if m.overlay == overlayDevices {
		return m.help.ShortHelpView(deviceKeys(m.keys).ShortHelp())
	}
	return m.help.ShortHelpView(m.keys.ShortHelp())
}
