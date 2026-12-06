package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Theme settings accepted by [ParseTheme].
const (
	ThemeAuto         = "auto"
	ThemeGruvboxDark  = "gruvbox-dark"
	ThemeGruvboxLight = "gruvbox-light"
)

// ParseTheme normalizes a theme setting; blank selects auto, which follows
// the terminal's background color.
func ParseTheme(value string) (string, error) {
	switch theme := strings.ToLower(strings.TrimSpace(value)); theme {
	case "", ThemeAuto:
		return ThemeAuto, nil
	case ThemeGruvboxDark, ThemeGruvboxLight:
		return theme, nil
	}
	return "", fmt.Errorf("unknown theme %q (available: %s, %s, %s)",
		value, ThemeAuto, ThemeGruvboxDark, ThemeGruvboxLight)
}

// palette holds the gruvbox colors the TUI uses. The background is left to
// the terminal: only text and accents are painted.
type palette struct {
	name   string
	bg1    color.Color
	bg2    color.Color
	bg3    color.Color
	fg     color.Color
	fg2    color.Color
	fg4    color.Color
	gray   color.Color
	red    color.Color
	green  color.Color
	yellow color.Color
	blue   color.Color
	purple color.Color
	aqua   color.Color
	orange color.Color
}

// https://github.com/morhetz/gruvbox, bright accents for dark backgrounds.
func gruvboxDark() palette {
	return palette{
		name:   ThemeGruvboxDark,
		bg1:    lipgloss.Color("#3c3836"),
		bg2:    lipgloss.Color("#504945"),
		bg3:    lipgloss.Color("#665c54"),
		fg:     lipgloss.Color("#ebdbb2"),
		fg2:    lipgloss.Color("#d5c4a1"),
		fg4:    lipgloss.Color("#a89984"),
		gray:   lipgloss.Color("#928374"),
		red:    lipgloss.Color("#fb4934"),
		green:  lipgloss.Color("#b8bb26"),
		yellow: lipgloss.Color("#fabd2f"),
		blue:   lipgloss.Color("#83a598"),
		purple: lipgloss.Color("#d3869b"),
		aqua:   lipgloss.Color("#8ec07c"),
		orange: lipgloss.Color("#fe8019"),
	}
}

// Faded accents keep contrast on gruvbox's cream background.
func gruvboxLight() palette {
	return palette{
		name:   ThemeGruvboxLight,
		bg1:    lipgloss.Color("#ebdbb2"),
		bg2:    lipgloss.Color("#d5c4a1"),
		bg3:    lipgloss.Color("#bdae93"),
		fg:     lipgloss.Color("#3c3836"),
		fg2:    lipgloss.Color("#504945"),
		fg4:    lipgloss.Color("#7c6f64"),
		gray:   lipgloss.Color("#928374"),
		red:    lipgloss.Color("#9d0006"),
		green:  lipgloss.Color("#79740e"),
		yellow: lipgloss.Color("#b57614"),
		blue:   lipgloss.Color("#076678"),
		purple: lipgloss.Color("#8f3f71"),
		aqua:   lipgloss.Color("#427b58"),
		orange: lipgloss.Color("#af3a03"),
	}
}

type styles struct {
	base     lipgloss.Style
	brand    lipgloss.Style
	title    lipgloss.Style
	artist   lipgloss.Style
	album    lipgloss.Style
	muted    lipgloss.Style
	faint    lipgloss.Style
	playing  lipgloss.Style
	paused   lipgloss.Style
	on       lipgloss.Style
	heading  lipgloss.Style
	tab      lipgloss.Style
	selected lipgloss.Style
	cursor   lipgloss.Style
	barDone  lipgloss.Style
	barLeft  lipgloss.Style
	err      lipgloss.Style
	notice   lipgloss.Style
	artBox   lipgloss.Style
}

func newStyles(p palette) styles {
	plain := lipgloss.NewStyle()
	return styles{
		base:     plain.Foreground(p.fg),
		brand:    plain.Foreground(p.orange).Bold(true),
		title:    plain.Foreground(p.fg).Bold(true),
		artist:   plain.Foreground(p.yellow),
		album:    plain.Foreground(p.fg4).Italic(true),
		muted:    plain.Foreground(p.fg4),
		faint:    plain.Foreground(p.gray),
		playing:  plain.Foreground(p.green).Bold(true),
		paused:   plain.Foreground(p.yellow).Bold(true),
		on:       plain.Foreground(p.aqua),
		heading:  plain.Foreground(p.orange).Bold(true),
		tab:      plain.Foreground(p.aqua).Bold(true).Underline(true),
		selected: plain.Foreground(p.fg).Background(p.bg1).Bold(true),
		cursor:   plain.Foreground(p.orange).Background(p.bg1).Bold(true),
		barDone:  plain.Foreground(p.green),
		barLeft:  plain.Foreground(p.bg2),
		err:      plain.Foreground(p.red).Bold(true),
		notice:   plain.Foreground(p.orange),
		artBox:   plain.Foreground(p.bg3),
	}
}

func inputStyles(p palette) textinput.Styles {
	plain := lipgloss.NewStyle()
	state := textinput.StyleState{
		Text:        plain.Foreground(p.fg),
		Placeholder: plain.Foreground(p.gray),
		Suggestion:  plain.Foreground(p.gray),
		Prompt:      plain.Foreground(p.orange),
	}
	return textinput.Styles{
		Focused: state,
		Blurred: state,
		Cursor:  textinput.CursorStyle{Color: p.orange, Shape: tea.CursorBar},
	}
}

func helpStyles(p palette) help.Styles {
	plain := lipgloss.NewStyle()
	return help.Styles{
		Ellipsis:       plain.Foreground(p.gray),
		ShortKey:       plain.Foreground(p.aqua),
		ShortDesc:      plain.Foreground(p.fg4),
		ShortSeparator: plain.Foreground(p.bg3),
		FullKey:        plain.Foreground(p.aqua),
		FullDesc:       plain.Foreground(p.fg4),
		FullSeparator:  plain.Foreground(p.bg3),
	}
}
