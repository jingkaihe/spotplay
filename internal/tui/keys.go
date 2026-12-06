package tui

import "charm.land/bubbles/v2/key"

type keyMap struct {
	PlayPause key.Binding
	Next      key.Binding
	Previous  key.Binding
	SeekBack  key.Binding
	SeekAhead key.Binding
	VolDown   key.Binding
	VolUp     key.Binding
	Shuffle   key.Binding
	Repeat    key.Binding
	Devices   key.Binding
	Refresh   key.Binding
	Help      key.Binding
	Quit      key.Binding

	Up     key.Binding
	Down   key.Binding
	Choose key.Binding
	Close  key.Binding
}

func defaultKeyMap() keyMap {
	return keyMap{
		PlayPause: key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "play/pause")),
		Next:      key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next")),
		Previous:  key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "previous")),
		SeekBack:  key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "back 10s")),
		SeekAhead: key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "ahead 10s")),
		VolDown:   key.NewBinding(key.WithKeys("-", "_"), key.WithHelp("-", "volume down")),
		VolUp:     key.NewBinding(key.WithKeys("+", "="), key.WithHelp("+", "volume up")),
		Shuffle:   key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "shuffle")),
		Repeat:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "repeat")),
		Devices:   key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "devices")),
		Refresh:   key.NewBinding(key.WithKeys("R", "ctrl+r"), key.WithHelp("R", "refresh")),
		Help:      key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Quit:      key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),

		Up:     key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:   key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		Choose: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "play here")),
		Close:  key.NewBinding(key.WithKeys("esc", "d"), key.WithHelp("esc", "close")),
	}
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.PlayPause, k.Next, k.Previous, k.SeekAhead, k.VolUp, k.Devices, k.Help, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.PlayPause, k.Next, k.Previous, k.SeekBack, k.SeekAhead},
		{k.VolUp, k.VolDown, k.Shuffle, k.Repeat},
		{k.Devices, k.Refresh, k.Help, k.Quit},
	}
}

// deviceKeys is the help shown while choosing a device.
type deviceKeys keyMap

func (k deviceKeys) ShortHelp() []key.Binding {
	return []key.Binding{k.Up, k.Down, k.Choose, k.Close}
}

func (k deviceKeys) FullHelp() [][]key.Binding {
	return [][]key.Binding{k.ShortHelp()}
}
