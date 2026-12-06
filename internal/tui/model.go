package tui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"spotplay/internal/commands"
)

const (
	// Reads poll gently: every request counts toward Spotify's rate limit.
	pollPlaying = 5 * time.Second
	pollIdle    = 10 * time.Second
	minPoll     = 2 * time.Second
	// Connect takes a moment to report a change it has accepted.
	settleDelay = 800 * time.Millisecond
	tickEvery   = 500 * time.Millisecond

	seekStep        = 10 * time.Second
	volumeStep      = 5
	maxQueuedWrites = 4
	messageTTL      = 6 * time.Second
)

type overlay int

const (
	overlayNone overlay = iota
	overlayDevices
	overlayHelp
)

type messageKind int

const (
	messageInfo messageKind = iota
	messageNotice
	messageError
)

// action is a write: the arguments of the spotplay command that makes it,
// sent once.
type action struct {
	args  []string
	label string
	// coalesce replaces a queued write of the same command, so holding a key
	// sends only the final volume or position.
	coalesce bool
	// reload refetches the queue afterwards.
	reload bool
	// done reports success, e.g. by updating a list.
	done func(*model)
}

// confirmation is a write that waits for the user to press y.
type confirmation struct {
	prompt string
	action action
}

type model struct {
	ctx      context.Context
	player   player
	now      func() time.Time
	cooldown func(time.Time) (time.Time, error)
	// after delivers msg once d has passed; tests record it instead.
	after func(d time.Duration, msg tea.Msg) tea.Cmd
	keys  keyMap
	help  help.Model
	cover *coverArt

	theme   string
	palette palette
	styles  styles

	width, height int
	overlay       overlay

	loaded   bool
	playback *playback
	measured time.Time // when playback.Progress was current
	// confirmed is the latest state Spotify reported, restored when a write
	// fails after the view already showed its effect.
	confirmed   *playback
	confirmedAt time.Time

	// lists[0] is the queue; the others are the browser's history.
	lists    []*listView
	queueFor string // URI of the item the queue follows

	searching bool
	search    textinput.Model
	searchTab int
	confirm   *confirmation

	devices      []device
	deviceCursor int

	statusBusy  bool
	queueBusy   bool
	devicesBusy bool
	pollGen     int

	// writes[0] is in flight. Each write bumps writeGen, which discards reads
	// that started before it.
	writes   []action
	writeGen int

	cooldownUntil time.Time

	message     string
	messageKind messageKind
	messageAt   time.Time
}

type pollMsg struct{ gen int }

type tickMsg struct{}

type statusMsg struct {
	gen      int
	playback *playback
	notice   string
	err      error
}

type queueMsg struct {
	gen    int
	uri    string
	items  []item
	notice string
	err    error
}

type devicesMsg struct {
	devices []device
	err     error
}

type pageMsg struct {
	tab    *listTab
	offset int
	items  []item
	more   bool
	err    error
}

type writeDoneMsg struct {
	action action
	err    error
}

func newModel(
	ctx context.Context,
	p player,
	theme string,
	cover *coverArt,
	now func() time.Time,
	cooldown func(time.Time) (time.Time, error),
) model {
	search := textinput.New()
	search.Prompt = ""
	search.Placeholder = "songs, artists, albums or playlists"
	search.CharLimit = 200
	m := model{
		ctx:      ctx,
		player:   p,
		now:      now,
		cooldown: cooldown,
		after:    after,
		keys:     defaultKeyMap(),
		help:     help.New(),
		cover:    cover,
		theme:    theme,
		width:    80,
		height:   24,
		lists:    []*listView{newQueueView()},
		search:   search,
	}
	// Auto starts dark until the terminal reports its background.
	m.applyTheme(theme != ThemeGruvboxLight)
	return m
}

func (m *model) applyTheme(dark bool) {
	m.palette = gruvboxDark()
	if !dark {
		m.palette = gruvboxLight()
	}
	m.styles = newStyles(m.palette)
	m.help.Styles = helpStyles(m.palette)
	m.search.SetStyles(inputStyles(m.palette))
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		func() tea.Msg { return pollMsg{} },
		m.after(tickEvery, tickMsg{}),
	}
	if m.theme == ThemeAuto {
		cmds = append(cmds, tea.RequestBackgroundColor)
	}
	if m.cover.awaitingTerminalVersion() {
		cmds = append(cmds, tea.RequestTerminalVersion)
	}
	return tea.Batch(cmds...)
}

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.SetWidth(max(0, msg.Width-2))
		m.cover.refreshCellSize()
		m.scroll()
		return m, m.syncCover()
	case tea.BackgroundColorMsg:
		if m.theme == ThemeAuto {
			m.applyTheme(msg.IsDark())
		}
		return m, nil
	case tea.TerminalVersionMsg:
		if !m.cover.terminalVersion(msg.Name) {
			return m, nil
		}
		// Placeholder cells identify images by 24-bit color.
		trueColor := func() tea.Msg { return tea.ColorProfileMsg{Profile: colorprofile.TrueColor} }
		return m, tea.Batch(trueColor, m.syncCover())
	case tickMsg:
		return m, m.after(tickEvery, tickMsg{})
	case pollMsg:
		if msg.gen != m.pollGen {
			return m, nil
		}
		return m.poll()
	case statusMsg:
		return m.handleStatus(msg)
	case queueMsg:
		return m.handleQueue(msg)
	case devicesMsg:
		return m.handleDevices(msg)
	case pageMsg:
		return m.handlePage(msg)
	case writeDoneMsg:
		return m.handleWriteDone(msg)
	case coverLoadedMsg:
		m.cover.loaded(msg)
		return m, m.syncCover()
	case coverRenderedMsg:
		m.cover.rendered(msg)
		return m, m.syncCover()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	if m.searching {
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}
	return m, nil
}

// progress is the playback position now, advanced locally between polls.
func (m model) progress() time.Duration {
	pb := m.playback
	if pb == nil {
		return 0
	}
	position := pb.Progress
	if pb.Playing {
		position += max(0, m.now().Sub(m.measured))
	}
	if pb.Item != nil && pb.Item.Duration > 0 {
		position = min(position, pb.Item.Duration)
	}
	return position
}

func (m model) currentURI() string {
	if m.playback == nil || m.playback.Item == nil {
		return ""
	}
	return m.playback.Item.URI
}

func (m model) queueTab() *listTab {
	return m.lists[0].tabs[0]
}

func (m model) view() *listView {
	return m.lists[len(m.lists)-1]
}

func (m *model) schedulePoll(after time.Duration) tea.Cmd {
	m.pollGen++
	return m.after(after, pollMsg{gen: m.pollGen})
}

// pollDelay polls sooner near the end of a track, to show the next one.
func (m model) pollDelay() time.Duration {
	pb := m.playback
	if pb == nil || pb.Item == nil || !pb.Playing {
		return pollIdle
	}
	delay := pollPlaying
	if pb.Item.Duration > 0 {
		left := pb.Item.Duration - m.progress()
		delay = min(delay, max(left+750*time.Millisecond, minPoll))
	}
	return delay
}

func (m model) poll() (model, tea.Cmd) {
	now := m.now()
	if m.cooldownUntil.After(now) {
		// Spotify asked us to back off; the CLI would refuse anyway.
		return m, m.schedulePoll(m.cooldownUntil.Sub(now) + time.Second)
	}
	if m.statusBusy {
		return m, nil // The reply schedules the next poll.
	}
	m.statusBusy = true
	ctx, p, gen := m.ctx, m.player, m.writeGen
	return m, func() tea.Msg {
		pb, notice, err := p.Status(ctx)
		return statusMsg{gen: gen, playback: pb, notice: notice, err: err}
	}
}

func (m model) handleStatus(msg statusMsg) (tea.Model, tea.Cmd) {
	m.statusBusy = false
	if msg.err != nil {
		m.fail(msg.err)
		return m, m.schedulePoll(m.retryDelay())
	}
	if msg.gen != m.writeGen || len(m.writes) > 0 {
		// A write started after this read, so the read may predate it. The
		// last write schedules a fresh read when it finishes, unless it
		// already has, in which case that read found this one busy.
		if len(m.writes) > 0 {
			return m, nil
		}
		return m, m.schedulePoll(settleDelay)
	}
	m.loaded = true
	m.playback, m.measured = msg.playback, m.now()
	m.confirmed, m.confirmedAt = m.playback, m.measured
	if msg.notice != "" {
		m.setMessage(msg.notice, messageNotice)
	}
	cmds := []tea.Cmd{m.schedulePoll(m.pollDelay()), m.syncCover()}
	if uri := m.currentURI(); uri != m.queueFor && !m.queueBusy {
		cmds = append(cmds, m.fetchQueue())
	}
	m.scroll()
	return m, tea.Batch(cmds...)
}

func (m *model) retryDelay() time.Duration {
	if wait := m.cooldownUntil.Sub(m.now()); wait > 0 {
		return wait + time.Second
	}
	return pollIdle
}

func (m *model) fetchQueue() tea.Cmd {
	uri := m.currentURI()
	if uri == "" {
		m.queueTab().setEntries(nil)
		m.queueFor = ""
		return nil
	}
	m.queueBusy = true
	ctx, p, gen := m.ctx, m.player, m.writeGen
	return func() tea.Msg {
		items, notice, err := p.Queue(ctx)
		return queueMsg{gen: gen, uri: uri, items: items, notice: notice, err: err}
	}
}

func (m model) handleQueue(msg queueMsg) (tea.Model, tea.Cmd) {
	m.queueBusy = false
	if msg.err != nil {
		m.fail(msg.err)
		return m, nil
	}
	if msg.gen != m.writeGen {
		// A write may have changed the queue since; the next read fetches it.
		return m, nil
	}
	if msg.uri != m.currentURI() {
		return m, m.fetchQueue() // The track changed while loading.
	}
	m.queueTab().setEntries(msg.items)
	m.queueFor = msg.uri
	m.scroll()
	if msg.notice != "" {
		m.setMessage(msg.notice, messageNotice)
	}
	return m, nil
}

func (m *model) fetchDevices() tea.Cmd {
	if m.devicesBusy {
		return nil
	}
	m.devicesBusy = true
	ctx, p := m.ctx, m.player
	return func() tea.Msg {
		devices, err := p.Devices(ctx)
		return devicesMsg{devices: devices, err: err}
	}
}

func (m model) handleDevices(msg devicesMsg) (tea.Model, tea.Cmd) {
	m.devicesBusy = false
	if msg.err != nil {
		m.fail(msg.err)
		return m, nil
	}
	m.devices = msg.devices
	m.deviceCursor = max(0, slices.IndexFunc(m.devices, func(d device) bool { return d.Active }))
	return m, nil
}

// load fetches a tab's next page.
func (m *model) load(t *listTab) tea.Cmd {
	if t.loading || (t.loaded && !t.more) {
		return nil
	}
	t.loading, t.err = true, ""
	offset := len(t.entries)
	args := t.source.command(offset)
	ctx, p := m.ctx, m.player
	return func() tea.Msg {
		data, err := p.Read(ctx, args...)
		var items []item
		var more bool
		if err == nil {
			items, more, err = parsePage(data)
		}
		return pageMsg{tab: t, offset: offset, items: items, more: more, err: err}
	}
}

func (m model) handlePage(msg pageMsg) (tea.Model, tea.Cmd) {
	t := msg.tab
	if msg.offset != len(t.entries) {
		return m, nil // The list changed while loading.
	}
	t.loading = false
	if msg.err != nil {
		t.err = clean(msg.err.Error())
		m.fail(msg.err)
		return m, nil
	}
	t.loaded, t.more = true, msg.more && len(msg.items) > 0
	t.entries = append(slices.Clone(t.entries), msg.items...)
	if t.wantsMore() && t == m.view().current() {
		return m, m.load(t)
	}
	return m, nil
}

func (m *model) fail(err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	now := m.now()
	if until, cooldownErr := m.cooldown(now); cooldownErr == nil && until.After(now) {
		m.cooldownUntil = until
	}
	m.setMessage(clean(err.Error()), messageError)
}

func (m *model) setMessage(text string, kind messageKind) {
	m.message, m.messageKind, m.messageAt = text, kind, m.now()
}

func (m *model) syncCover() tea.Cmd {
	var it *item
	if m.playback != nil {
		it = m.playback.Item
	}
	cols, rows := m.coverBox()
	return m.cover.sync(m.ctx, m.player, coverURL(it), cols, rows)
}

// scroll keeps every tab's cursor on screen.
func (m *model) scroll() {
	rows := m.listRows()
	for _, v := range m.lists {
		for _, t := range v.tabs {
			t.scroll(rows)
		}
	}
}

// canWrite reports whether a write can be queued, telling the user if not.
func (m *model) canWrite(a action) bool {
	if a.coalesce && len(m.writes) > 1 && m.writes[len(m.writes)-1].args[0] == a.args[0] {
		return true
	}
	if len(m.writes) < maxQueuedWrites {
		return true
	}
	m.setMessage("Still sending earlier changes", messageNotice)
	return false
}

// enqueue sends a write after those already queued. Writes go one at a time
// and are never retried.
func (m model) enqueue(a action) (model, tea.Cmd) {
	m.writeGen++
	m.writes = slices.Clone(m.writes)
	if last := len(m.writes) - 1; a.coalesce && last > 0 && m.writes[last].args[0] == a.args[0] {
		m.writes[last] = a
		return m, nil
	}
	m.writes = append(m.writes, a)
	if len(m.writes) > 1 {
		return m, nil
	}
	return m, m.send(a)
}

func (m model) send(a action) tea.Cmd {
	ctx, p := m.ctx, m.player
	return func() tea.Msg {
		r, err := commands.Build(a.args...)
		if err == nil {
			err = p.Send(ctx, r)
		}
		return writeDoneMsg{action: a, err: err}
	}
}

func (m model) handleWriteDone(msg writeDoneMsg) (tea.Model, tea.Cmd) {
	if len(m.writes) > 0 {
		m.writes = slices.Clone(m.writes[1:])
	}
	if msg.action.reload {
		m.queueFor = ""
	}
	if msg.err != nil {
		// Later writes assumed this one worked, so drop them and show what
		// Spotify last reported until the next read.
		m.fail(msg.err)
		m.writes = nil
		m.writeGen++
		m.queueFor = ""
		m.playback, m.measured = m.confirmed, m.confirmedAt
		return m, tea.Batch(m.schedulePoll(m.retryDelay()), m.syncCover())
	}
	if msg.action.done != nil {
		msg.action.done(&m)
	}
	if len(m.writes) > 0 {
		return m, m.send(m.writes[0])
	}
	return m, m.schedulePoll(settleDelay)
}

// edit shows a write's effect before Spotify confirms it.
func (m *model) edit(change func(*playback)) {
	next := *m.playback
	next.Progress = m.progress()
	m.measured = m.now()
	change(&next)
	m.playback = &next
}

func (m model) togglePlay() (tea.Model, tea.Cmd) {
	a := action{args: []string{"play"}, label: "Resuming"}
	if m.playback != nil && m.playback.Playing {
		a = action{args: []string{"pause"}, label: "Pausing"}
	}
	if !m.canWrite(a) {
		return m, nil
	}
	if m.playback != nil {
		m.edit(func(pb *playback) { pb.Playing = a.args[0] == "play" })
	}
	return m.enqueue(a)
}

func (m model) skip(forward bool) (tea.Model, tea.Cmd) {
	a := action{args: []string{"previous"}, label: "Going back", reload: true}
	if forward {
		a = action{args: []string{"next"}, label: "Skipping", reload: true}
	}
	if !m.canWrite(a) {
		return m, nil
	}
	if m.playback != nil && m.playback.Item != nil {
		queue := m.queueTab()
		if forward && len(queue.entries) > 0 {
			next := queue.entries[0]
			m.edit(func(pb *playback) { pb.Item, pb.Progress = &next, 0 })
			queue.entries = slices.Clone(queue.entries[1:])
			queue.move(-1)
			m.queueFor = next.URI
		} else {
			m.edit(func(pb *playback) { pb.Progress = 0 })
		}
	}
	m, cmd := m.enqueue(a)
	return m, tea.Batch(cmd, m.syncCover())
}

func (m model) seek(delta time.Duration) (tea.Model, tea.Cmd) {
	if m.playback == nil || m.playback.Item == nil {
		return m, nil
	}
	position := max(0, m.progress()+delta)
	if d := m.playback.Item.Duration; d > 0 {
		position = min(position, max(0, d-time.Second))
	}
	ms := strconv.FormatInt(position.Milliseconds(), 10)
	a := action{args: []string{"seek", ms}, label: "Seeking", coalesce: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.edit(func(pb *playback) { pb.Progress = position })
	return m.enqueue(a)
}

func (m model) volume(delta int) (tea.Model, tea.Cmd) {
	if m.playback == nil {
		return m, nil
	}
	if m.playback.Device.Volume < 0 {
		m.setMessage("This device doesn't report its volume", messageNotice)
		return m, nil
	}
	volume := max(0, min(100, m.playback.Device.Volume+delta))
	a := action{args: []string{"volume", strconv.Itoa(volume)}, label: "Setting volume", coalesce: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.edit(func(pb *playback) { pb.Device.Volume = volume })
	return m.enqueue(a)
}

func (m model) toggleShuffle() (tea.Model, tea.Cmd) {
	if m.playback == nil {
		return m, nil
	}
	state := "on"
	if m.playback.Shuffle {
		state = "off"
	}
	a := action{args: []string{"shuffle", state}, label: "Shuffle " + state, reload: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.edit(func(pb *playback) { pb.Shuffle = state == "on" })
	return m.enqueue(a)
}

func (m model) cycleRepeat() (tea.Model, tea.Cmd) {
	if m.playback == nil {
		return m, nil
	}
	mode := map[string]string{"off": "context", "context": "track", "track": "off"}[m.playback.Repeat]
	a := action{args: []string{"repeat", mode}, label: "Repeat " + repeatLabel(mode), reload: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.edit(func(pb *playback) { pb.Repeat = mode })
	return m.enqueue(a)
}

func (m model) transfer() (tea.Model, tea.Cmd) {
	if m.deviceCursor >= len(m.devices) {
		return m, nil
	}
	target := m.devices[m.deviceCursor]
	if target.Restricted {
		m.setMessage(target.Name+" can't be controlled remotely", messageNotice)
		return m, nil
	}
	a := action{args: []string{"transfer", "--", target.ID}, label: "Moving playback to " + target.Name, reload: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.overlay = overlayNone
	if m.playback != nil {
		m.edit(func(pb *playback) { pb.Device = target })
	}
	return m.enqueue(a)
}

// choose plays the selected track, in the album, artist or playlist being
// browsed, or opens the selected album, artist or playlist.
func (m model) choose() (tea.Model, tea.Cmd) {
	v := m.view()
	it, ok := v.current().selected()
	if !ok {
		return m, nil
	}
	if !playable(it) {
		return m.open(newItemView(it))
	}
	if v.kind == listQueue {
		m.setMessage("Spotify can't jump ahead in the queue; press n to skip", messageNotice)
		return m, nil
	}
	args := []string{"play", "--", it.URI}
	if v.playsInContext() {
		// Keep playing the rest of the album, artist or playlist.
		args = []string{"play", "--context", v.uri, "--", it.URI}
	}
	a := action{args: args, label: "Playing " + it.Name, reload: true}
	if !m.canWrite(a) {
		return m, nil
	}
	if m.playback != nil {
		m.edit(func(pb *playback) { pb.Item, pb.Progress, pb.Playing = &it, 0, true })
	}
	m.queueFor = "" // The queue reloads once Spotify confirms.
	m.queueTab().setEntries(nil)
	m, cmd := m.enqueue(a)
	return m, tea.Batch(cmd, m.syncCover())
}

// open shows a list on top of the current one.
func (m model) open(v *listView) (tea.Model, tea.Cmd) {
	if v == nil {
		return m, nil
	}
	m.lists = append(slices.Clone(m.lists), v)
	return m, m.load(v.current())
}

func (m model) back() (tea.Model, tea.Cmd) {
	if len(m.lists) > 1 {
		m.lists = slices.Clone(m.lists[:len(m.lists)-1])
	}
	return m, nil
}

// openRelated opens the album or first artist of the selected track, or the
// podcast of an episode.
func (m model) openRelated(album bool) (tea.Model, tea.Cmd) {
	it, ok := m.view().current().selected()
	if !ok || !playable(it) {
		return m, nil
	}
	if album && it.ShowURI != "" && m.view().kind != listShow {
		name := it.Album
		if len(it.Artists) > 0 {
			name = it.Artists[0]
		}
		return m.open(newItemView(item{Type: "show", URI: it.ShowURI, Name: name}))
	}
	if album && it.AlbumURI != "" {
		return m.open(newItemView(item{Type: "album", URI: it.AlbumURI, Name: it.Album, Artists: it.Artists}))
	}
	if !album && len(it.ArtistURIs) > 0 && it.ArtistURIs[0] != "" {
		return m.open(newItemView(item{Type: "artist", URI: it.ArtistURIs[0], Name: it.Artists[0]}))
	}
	return m, nil
}

func (m model) addToQueue() (tea.Model, tea.Cmd) {
	it, ok := m.view().current().selected()
	if !ok || !playable(it) || m.view().kind == listQueue {
		return m, nil
	}
	a := action{
		args:   []string{"queue", "add", "--", it.URI},
		label:  "Adding " + it.Name + " to the queue",
		reload: true,
		done: func(m *model) {
			m.setMessage("Added “"+it.Name+"” to the queue", messageInfo)
		},
	}
	if !m.canWrite(a) {
		return m, nil
	}
	return m.enqueue(a)
}

// remove takes the selected track out of the queue, or out of the playlist
// being browsed once the user confirms.
func (m model) remove() (tea.Model, tea.Cmd) {
	v := m.view()
	t := v.current()
	it, ok := t.selected()
	if !ok || !playable(it) {
		return m, nil
	}
	switch v.kind {
	case listQueue:
		a := action{args: []string{"queue", "remove", "--", it.URI}, label: "Removing " + it.Name, reload: true}
		if !m.canWrite(a) {
			return m, nil
		}
		t.remove(it.URI)
		m.queueFor = m.currentURI() // Show the edit until the queue reloads.
		return m.enqueue(a)
	case listPlaylist:
		name := strings.TrimPrefix(v.title, "Playlist · ")
		m.confirm = &confirmation{
			prompt: "Remove “" + it.Name + "” from “" + name + "”?",
			action: action{
				args:  []string{"playlist", "remove", "--", v.uri, it.URI},
				label: "Removing " + it.Name,
				done: func(m *model) {
					t.remove(it.URI)
					m.setMessage("Removed “"+it.Name+"” from “"+name+"”", messageInfo)
				},
			},
		}
		return m, nil
	}
	m.setMessage("Only tracks in the queue or a playlist can be removed", messageNotice)
	return m, nil
}

func (m model) switchTab(delta int) (tea.Model, tea.Cmd) {
	v := m.view()
	if len(v.tabs) < 2 {
		return m, nil
	}
	v.tab = (v.tab + delta + len(v.tabs)) % len(v.tabs)
	return m, m.load(v.current())
}

func (m model) moveCursor(delta int) (tea.Model, tea.Cmd) {
	t := m.view().current()
	t.move(delta)
	t.scroll(m.listRows())
	if t.wantsMore() {
		return m, m.load(t)
	}
	return m, nil
}

// startSearch focuses the search box, keeping the terms being browsed.
func (m model) startSearch() (tea.Model, tea.Cmd) {
	m.searching = true
	m.overlay = overlayNone
	if v := m.view(); v.kind == listSearch {
		m.search.SetValue(v.term)
		m.searchTab = v.tab
	}
	m.search.CursorEnd()
	return m, m.search.Focus()
}

func (m model) submitSearch() (tea.Model, tea.Cmd) {
	term := strings.TrimSpace(m.search.Value())
	if term == "" {
		return m, nil
	}
	m.searching = false
	m.search.Blur()
	if m.view().kind == listSearch {
		// Refining a search replaces it rather than piling up history.
		m.lists = slices.Clone(m.lists[:len(m.lists)-1])
	}
	return m.open(newSearchView(term, m.searchTab))
}

func (m model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := m.keys
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if c := m.confirm; c != nil {
		m.confirm = nil
		if !key.Matches(msg, k.Yes) || !m.canWrite(c.action) {
			return m, nil
		}
		return m.enqueue(c.action)
	}
	if m.searching {
		switch {
		case key.Matches(msg, k.Submit):
			return m.submitSearch()
		case key.Matches(msg, k.Cancel):
			m.searching = false
			m.search.Blur()
			return m, nil
		case key.Matches(msg, k.NextTab):
			m.searchTab = (m.searchTab + 1) % len(searchKinds)
			return m, nil
		case key.Matches(msg, k.PrevTab):
			m.searchTab = (m.searchTab + len(searchKinds) - 1) % len(searchKinds)
			return m, nil
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}
	if key.Matches(msg, k.Quit) {
		return m, tea.Quit
	}
	switch m.overlay {
	case overlayDevices:
		switch {
		case key.Matches(msg, k.Up):
			m.deviceCursor = max(0, m.deviceCursor-1)
			return m, nil
		case key.Matches(msg, k.Down):
			m.deviceCursor = max(0, min(len(m.devices)-1, m.deviceCursor+1))
			return m, nil
		case key.Matches(msg, k.Choose):
			return m.transfer()
		case key.Matches(msg, k.Close):
			m.overlay = overlayNone
			return m, nil
		case key.Matches(msg, k.PageUp, k.PageDown, k.HalfUp, k.HalfDown, k.Top, k.Bottom):
			return m, nil // Don't move the list hidden behind the picker.
		}
	case overlayHelp:
		if key.Matches(msg, k.Help, k.Close) {
			m.overlay = overlayNone
			return m, nil
		}
	}

	rows := m.listRows()
	switch {
	case key.Matches(msg, k.Help):
		m.overlay = overlayHelp
	case key.Matches(msg, k.Devices):
		m.overlay = overlayDevices
		return m, m.fetchDevices()
	case key.Matches(msg, k.Refresh):
		m.queueFor = ""
		m.pollGen++ // Supersede the scheduled poll.
		return m.poll()
	case key.Matches(msg, k.Search):
		return m.startSearch()
	case key.Matches(msg, k.Playlists):
		if m.view().kind == listPlaylists {
			return m, nil
		}
		return m.open(newPlaylistsView())
	case key.Matches(msg, k.Up):
		return m.moveCursor(-1)
	case key.Matches(msg, k.Down):
		return m.moveCursor(1)
	case key.Matches(msg, k.PageUp):
		return m.moveCursor(-rows)
	case key.Matches(msg, k.PageDown):
		return m.moveCursor(rows)
	case key.Matches(msg, k.HalfUp):
		return m.moveCursor(-max(1, rows/2))
	case key.Matches(msg, k.HalfDown):
		return m.moveCursor(max(1, rows/2))
	case key.Matches(msg, k.Top):
		return m.moveCursor(-len(m.view().current().entries))
	case key.Matches(msg, k.Bottom):
		return m.moveCursor(len(m.view().current().entries))
	case key.Matches(msg, k.Choose):
		return m.choose()
	case key.Matches(msg, k.Enqueue):
		return m.addToQueue()
	case key.Matches(msg, k.Remove):
		return m.remove()
	case key.Matches(msg, k.Album):
		return m.openRelated(true)
	case key.Matches(msg, k.Artist):
		return m.openRelated(false)
	case key.Matches(msg, k.NextTab):
		return m.switchTab(1)
	case key.Matches(msg, k.PrevTab):
		return m.switchTab(-1)
	case key.Matches(msg, k.Back):
		return m.back()
	case key.Matches(msg, k.PlayPause):
		return m.togglePlay()
	case key.Matches(msg, k.Next):
		return m.skip(true)
	case key.Matches(msg, k.Previous):
		return m.skip(false)
	case key.Matches(msg, k.SeekBack):
		return m.seek(-seekStep)
	case key.Matches(msg, k.SeekAhead):
		return m.seek(seekStep)
	case key.Matches(msg, k.VolDown):
		return m.volume(-volumeStep)
	case key.Matches(msg, k.VolUp):
		return m.volume(volumeStep)
	case key.Matches(msg, k.Shuffle):
		return m.toggleShuffle()
	case key.Matches(msg, k.Repeat):
		return m.cycleRepeat()
	}
	return m, nil
}

func repeatLabel(mode string) string {
	switch mode {
	case "context":
		return "all"
	case "track":
		return "one"
	}
	return "off"
}
