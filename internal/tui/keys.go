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

	Search    key.Binding
	Playlists key.Binding
	Up        key.Binding
	Down      key.Binding
	PageUp    key.Binding
	PageDown  key.Binding
	HalfUp    key.Binding
	HalfDown  key.Binding
	Top       key.Binding
	Bottom    key.Binding
	Choose    key.Binding
	Enqueue   key.Binding
	Remove    key.Binding
	Album     key.Binding
	Artist    key.Binding
	NextTab   key.Binding
	PrevTab   key.Binding
	Back      key.Binding

	Yes    key.Binding
	No     key.Binding
	Submit key.Binding
	Cancel key.Binding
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
		Devices:   key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "devices")),
		Refresh:   key.NewBinding(key.WithKeys("R", "ctrl+r"), key.WithHelp("R", "refresh")),
		Help:      key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Quit:      key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),

		Search:    key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
		Playlists: key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "your playlists")),
		Up:        key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:      key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		PageUp:    key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "page up")),
		PageDown:  key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "page down")),
		// Like vim's ctrl+u and ctrl+d.
		HalfUp:   key.NewBinding(key.WithKeys("u", "ctrl+u"), key.WithHelp("u", "half page up")),
		HalfDown: key.NewBinding(key.WithKeys("d", "ctrl+d"), key.WithHelp("d", "half page down")),
		Top:      key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("g", "first")),
		Bottom:   key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("G", "last")),
		Choose:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "play/open")),
		Enqueue:  key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add to queue")),
		Remove:   key.NewBinding(key.WithKeys("x", "delete"), key.WithHelp("x", "remove")),
		Album:    key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "open album/podcast")),
		Artist:   key.NewBinding(key.WithKeys("O"), key.WithHelp("O", "open artist")),
		NextTab:  key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next tab")),
		PrevTab:  key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous tab")),
		Back:     key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),

		Yes:    key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "remove")),
		No:     key.NewBinding(key.WithKeys("n", "esc"), key.WithHelp("n", "keep")),
		Submit: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "search")),
		Cancel: key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
		Close:  key.NewBinding(key.WithKeys("esc", "D"), key.WithHelp("esc", "close")),
	}
}

func (k keyMap) FullHelp() [][]key.Binding {
	// Pairs share a row to keep the columns short.
	pair := func(keys, desc string) key.Binding {
		return key.NewBinding(key.WithKeys(keys), key.WithHelp(keys, desc))
	}
	return [][]key.Binding{
		{k.PlayPause, k.Next, k.Previous, k.SeekBack, k.SeekAhead, k.VolUp, k.VolDown, k.Shuffle, k.Repeat},
		{k.Search, k.Playlists, k.Up, k.Down, k.Choose, k.Enqueue, k.Remove, k.Album, k.Artist},
		{
			pair("u/d", "half page up/down"), pair("g/G", "first/last"), k.NextTab, k.Back,
			k.Devices, k.Refresh, k.Help, k.Quit,
		},
	}
}

// shortHelp is the footer for what is on screen.
func (m model) shortHelp() []key.Binding {
	k := m.keys
	switch {
	case m.confirm != nil:
		return []key.Binding{k.Yes, k.No}
	case m.searching:
		return []key.Binding{k.Submit, key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "type")), k.Cancel}
	case m.overlay == overlayDevices:
		return []key.Binding{k.Up, k.Down, key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "play here")), k.Close}
	case m.overlay == overlayHelp:
		return []key.Binding{key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "close help")), k.Quit}
	}
	v := m.view()
	if v.kind == listQueue {
		return []key.Binding{k.PlayPause, k.Next, k.Search, k.Playlists, k.Remove, k.Album, k.Devices, k.Help, k.Quit}
	}
	bindings := []key.Binding{k.Choose, k.Enqueue}
	if v.kind == listPlaylist {
		bindings = append(bindings, k.Remove)
	}
	if len(v.tabs) > 1 {
		bindings = append(bindings, k.NextTab)
	}
	return append(bindings, k.Back, k.Search, k.PlayPause, k.Help, k.Quit)
}
