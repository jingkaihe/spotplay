package tui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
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

// action is a write, sent once with commands.PlayerRequest(name, args...).
type action struct {
	name  string
	args  []string
	label string
	// coalesce replaces a queued write of the same name, so holding a key
	// sends only the final volume or position.
	coalesce bool
	// reload refetches the queue afterwards.
	reload bool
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

	queue    []item
	queueFor string // URI of the item the queue follows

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
	uri    string
	items  []item
	notice string
	err    error
}

type devicesMsg struct {
	devices []device
	err     error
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
		m.queue, m.queueFor = nil, ""
		return nil
	}
	m.queueBusy = true
	ctx, p := m.ctx, m.player
	return func() tea.Msg {
		items, notice, err := p.Queue(ctx)
		return queueMsg{uri: uri, items: items, notice: notice, err: err}
	}
}

func (m model) handleQueue(msg queueMsg) (tea.Model, tea.Cmd) {
	m.queueBusy = false
	if msg.err != nil {
		m.fail(msg.err)
		return m, nil
	}
	if msg.uri != m.currentURI() {
		// The track changed while loading; follow the new one.
		return m, m.fetchQueue()
	}
	m.queue, m.queueFor = msg.items, msg.uri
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

func (m model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.Quit) {
		return m, tea.Quit
	}
	switch m.overlay {
	case overlayDevices:
		switch {
		case key.Matches(msg, m.keys.Up):
			m.deviceCursor = max(0, m.deviceCursor-1)
			return m, nil
		case key.Matches(msg, m.keys.Down):
			m.deviceCursor = max(0, min(len(m.devices)-1, m.deviceCursor+1))
			return m, nil
		case key.Matches(msg, m.keys.Choose):
			return m.transfer()
		case key.Matches(msg, m.keys.Close):
			m.overlay = overlayNone
			return m, nil
		}
	case overlayHelp:
		if key.Matches(msg, m.keys.Help, m.keys.Close) {
			m.overlay = overlayNone
			return m, nil
		}
	}

	switch {
	case key.Matches(msg, m.keys.Help):
		m.overlay = overlayHelp
	case key.Matches(msg, m.keys.Devices):
		m.overlay = overlayDevices
		return m, m.fetchDevices()
	case key.Matches(msg, m.keys.Refresh):
		m.queueFor = ""
		m.pollGen++ // Supersede the scheduled poll.
		return m.poll()
	case key.Matches(msg, m.keys.PlayPause):
		return m.togglePlay()
	case key.Matches(msg, m.keys.Next):
		return m.skip(true)
	case key.Matches(msg, m.keys.Previous):
		return m.skip(false)
	case key.Matches(msg, m.keys.SeekBack):
		return m.seek(-seekStep)
	case key.Matches(msg, m.keys.SeekAhead):
		return m.seek(seekStep)
	case key.Matches(msg, m.keys.VolDown):
		return m.volume(-volumeStep)
	case key.Matches(msg, m.keys.VolUp):
		return m.volume(volumeStep)
	case key.Matches(msg, m.keys.Shuffle):
		return m.toggleShuffle()
	case key.Matches(msg, m.keys.Repeat):
		return m.cycleRepeat()
	}
	return m, nil
}

// canWrite reports whether a write can be queued, telling the user if not.
func (m *model) canWrite(a action) bool {
	if a.coalesce && len(m.writes) > 1 && m.writes[len(m.writes)-1].name == a.name {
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
	if last := len(m.writes) - 1; a.coalesce && last > 0 && m.writes[last].name == a.name {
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
		r, err := commands.PlayerRequest(a.name, a.args...)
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
		m.playback, m.measured = m.confirmed, m.confirmedAt
		return m, tea.Batch(m.schedulePoll(m.retryDelay()), m.syncCover())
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
	a := action{name: "play", label: "Resuming"}
	if m.playback != nil && m.playback.Playing {
		a = action{name: "pause", label: "Pausing"}
	}
	if !m.canWrite(a) {
		return m, nil
	}
	if m.playback != nil {
		m.edit(func(pb *playback) { pb.Playing = a.name == "play" })
	}
	return m.enqueue(a)
}

func (m model) skip(forward bool) (tea.Model, tea.Cmd) {
	a := action{name: "previous", label: "Going back", reload: true}
	if forward {
		a = action{name: "next", label: "Skipping", reload: true}
	}
	if !m.canWrite(a) {
		return m, nil
	}
	if m.playback != nil && m.playback.Item != nil {
		if forward && len(m.queue) > 0 {
			next := m.queue[0]
			m.edit(func(pb *playback) { pb.Item, pb.Progress = &next, 0 })
			m.queue, m.queueFor = m.queue[1:], next.URI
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
	a := action{name: "seek", args: []string{ms}, label: "Seeking", coalesce: true}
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
	a := action{name: "volume", args: []string{strconv.Itoa(volume)}, label: "Setting volume", coalesce: true}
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
	a := action{name: "shuffle", args: []string{state}, label: "Shuffle " + state, reload: true}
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
	a := action{name: "repeat", args: []string{mode}, label: "Repeat " + repeatLabel(mode), reload: true}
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
	a := action{name: "transfer", args: []string{target.ID}, label: "Moving playback to " + target.Name, reload: true}
	if !m.canWrite(a) {
		return m, nil
	}
	m.overlay = overlayNone
	if m.playback != nil {
		m.edit(func(pb *playback) { pb.Device = target })
	}
	return m.enqueue(a)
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
