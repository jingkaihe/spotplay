package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
)

type fakePlayer struct {
	status    *playback
	statusErr error
	notice    string
	queue     []item
	devices   []device
	sendErr   error
	cover     []byte
	// pages answers Read, keyed by the command line.
	pages map[string]string
	reads []string

	sent         []commands.Request
	statusCalls  int
	queueCalls   int
	devicesCalls int
	coverCalls   int
}

func (f *fakePlayer) Status(context.Context) (*playback, string, error) {
	f.statusCalls++
	if f.statusErr != nil {
		return nil, "", f.statusErr
	}
	if f.status == nil {
		return nil, f.notice, nil
	}
	pb := *f.status
	return &pb, f.notice, nil
}

func (f *fakePlayer) Queue(context.Context) ([]item, string, error) {
	f.queueCalls++
	return append([]item(nil), f.queue...), "", nil
}

func (f *fakePlayer) Devices(context.Context) ([]device, error) {
	f.devicesCalls++
	return append([]device(nil), f.devices...), nil
}

func (f *fakePlayer) Read(_ context.Context, args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	f.reads = append(f.reads, line)
	r, err := commands.Build(args...)
	if err != nil {
		return nil, err
	}
	if r.Method != "GET" {
		return nil, errors.New("not a read: " + line)
	}
	page, ok := f.pages[line]
	if !ok {
		return nil, errors.New("no page for " + line)
	}
	return []byte(page), nil
}

func (f *fakePlayer) Send(_ context.Context, r commands.Request) error {
	f.sent = append(f.sent, r)
	return f.sendErr
}

func (f *fakePlayer) Cover(context.Context, string) ([]byte, error) {
	f.coverCalls++
	return f.cover, nil
}

type timer struct {
	after time.Duration
	msg   tea.Msg
}

// harness runs a model's commands synchronously. Timers are recorded rather
// than waited for, and deferred commands are held until released.
type harness struct {
	t        *testing.T
	m        model
	player   *fakePlayer
	clock    time.Time
	cooldown time.Time
	timers   []timer
	hold     bool
	held     []tea.Cmd
}

type timerMsg timer

func newHarness(t *testing.T, p *fakePlayer, cover *coverArt) *harness {
	t.Helper()
	h := &harness{t: t, player: p, clock: time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)}
	h.m = newModel(t.Context(), p, ThemeAuto, cover,
		func() time.Time { return h.clock },
		func(time.Time) (time.Time, error) { return h.cooldown, nil },
	)
	h.m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		return func() tea.Msg { return timerMsg{after: d, msg: msg} }
	}
	h.send(tea.WindowSizeMsg{Width: 100, Height: 32})
	h.run(h.m.Init())
	return h
}

func (h *harness) send(msg tea.Msg) {
	h.t.Helper()
	next, cmd := h.m.Update(msg)
	h.m = next.(model)
	if h.hold {
		h.held = append(h.held, cmd)
		return
	}
	h.run(cmd)
}

func (h *harness) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, cmd := range msg {
			h.run(cmd)
		}
	case timerMsg:
		if _, tick := msg.msg.(tickMsg); !tick {
			h.timers = append(h.timers, timer(msg))
		}
	default:
		h.send(msg)
	}
}

func (h *harness) release() {
	h.hold = false
	held := h.held
	h.held = nil
	for _, cmd := range held {
		h.run(cmd)
	}
}

func (h *harness) press(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		h.send(keyPress(k))
	}
}

// poll delivers the latest scheduled poll, as the timer would.
func (h *harness) poll() timer {
	h.t.Helper()
	for i := len(h.timers) - 1; i >= 0; i-- {
		if _, ok := h.timers[i].msg.(pollMsg); ok {
			next := h.timers[i]
			h.timers = nil
			h.send(next.msg)
			return next
		}
	}
	require.Fail(h.t, "no poll scheduled")
	return timer{}
}

func (h *harness) lastPoll() time.Duration {
	h.t.Helper()
	for i := len(h.timers) - 1; i >= 0; i-- {
		if _, ok := h.timers[i].msg.(pollMsg); ok {
			return h.timers[i].after
		}
	}
	require.Fail(h.t, "no poll scheduled")
	return 0
}

func (h *harness) view() string {
	return ansi.Strip(h.m.View().Content)
}

func keyPress(value string) tea.KeyPressMsg {
	switch value {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	}
	runes := []rune(value)
	return tea.KeyPressMsg{Code: runes[0], Text: value}
}

func song(name string, seconds int) item {
	id := strings.ReplaceAll(strings.ToLower(name), " ", "") + strings.Repeat("0", 22)
	return item{
		URI:      "spotify:track:" + id[:22],
		Type:     "track",
		Name:     name,
		Artists:  []string{name + " Artist"},
		Album:    name + " Album",
		Duration: time.Duration(seconds) * time.Second,
		Images:   []artwork{{URL: "https://i.scdn.co/image/" + strings.ReplaceAll(name, " ", ""), Width: 640, Height: 640}},
	}
}

func playing() *fakePlayer {
	current := song("Song Title", 225)
	current.Artists = []string{"Artist A", "Artist B"}
	return &fakePlayer{
		status: &playback{
			Device:   device{ID: "kitchen", Name: "Kitchen", Type: "Speaker", Active: true, Volume: 55},
			Item:     &current,
			Progress: 83 * time.Second,
			Playing:  true,
			Repeat:   "off",
		},
		queue: []item{song("Second", 200), song("Third", 61)},
	}
}

func requestQuery(r commands.Request) string {
	return r.Method + " " + r.Path + "?" + r.Query.Encode()
}

func TestStatusAndQueueRender(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	require.Equal(t, 1, p.statusCalls)
	require.Equal(t, 1, p.queueCalls)
	view := h.view()
	for _, want := range []string{
		"♫ spotplay", "on Kitchen", "vol 55%",
		"Song Title", "Artist A, Artist B", "Song Title Album",
		"▶ Playing", "shuffle off · repeat off",
		"1:23", "3:45",
		"Up next", "1  Second  Second Artist", "3:20", "2  Third", "1:01",
		"space play/pause",
	} {
		assert.Contains(t, view, want)
	}
	assert.Len(t, strings.Split(h.m.View().Content, "\n"), 32, "the view fills the terminal")
	assert.Equal(t, "spotplay: Song Title · Artist A", h.m.View().WindowTitle)
	assert.Equal(t, pollPlaying, h.lastPoll())
}

func TestProgressAdvancesBetweenPolls(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.clock = h.clock.Add(10 * time.Second)
	assert.Equal(t, 93*time.Second, h.m.progress())
	assert.Contains(t, h.view(), "1:33")
	h.clock = h.clock.Add(time.Hour)
	assert.Equal(t, 225*time.Second, h.m.progress(), "capped at the track length")

	p := playing()
	p.status.Playing = false
	h = newHarness(t, p, nil)
	h.clock = h.clock.Add(10 * time.Second)
	assert.Equal(t, 83*time.Second, h.m.progress(), "paused playback stands still")
	assert.Contains(t, h.view(), "⏸ Paused")
	assert.Equal(t, pollIdle, h.lastPoll())
}

func TestPollSoonerNearTheEndOfATrack(t *testing.T) {
	p := playing()
	p.status.Progress = 222 * time.Second
	h := newHarness(t, p, nil)
	assert.Equal(t, 3*time.Second+750*time.Millisecond, h.lastPoll())
	p.status.Progress = 225 * time.Second
	h.poll()
	assert.Equal(t, minPoll, h.lastPoll(), "never polls in a tight loop")
}

func TestNothingPlaying(t *testing.T) {
	h := newHarness(t, &fakePlayer{}, nil)
	view := h.view()
	assert.Contains(t, view, "Nothing playing")
	assert.Contains(t, view, "press D to choose one")
	assert.Equal(t, 0, h.player.queueCalls)
	assert.Equal(t, pollIdle, h.lastPoll())
	assert.Equal(t, "spotplay", h.m.View().WindowTitle)
}

func TestThemeFollowsTerminalUnlessChosen(t *testing.T) {
	h := newHarness(t, playing(), nil)
	assert.Equal(t, ThemeGruvboxDark, h.m.palette.name, "auto starts dark")
	h.send(tea.BackgroundColorMsg{Color: lipgloss.Color("#fbf1c7")})
	assert.Equal(t, ThemeGruvboxLight, h.m.palette.name)
	h.send(tea.BackgroundColorMsg{Color: lipgloss.Color("#1d2021")})
	assert.Equal(t, ThemeGruvboxDark, h.m.palette.name)
	assert.Nil(t, h.m.View().BackgroundColor, "the terminal keeps its background")

	for _, theme := range []string{ThemeGruvboxDark, ThemeGruvboxLight} {
		m := newModel(t.Context(), &fakePlayer{}, theme, nil, time.Now, nil)
		assert.Equal(t, theme, m.palette.name)
		next, _ := m.Update(tea.BackgroundColorMsg{Color: lipgloss.Color("#fbf1c7")})
		assert.Equal(t, theme, next.(model).palette.name, "a chosen theme ignores the terminal")
		next, _ = m.Update(tea.BackgroundColorMsg{Color: lipgloss.Color("#000000")})
		assert.Equal(t, theme, next.(model).palette.name, "a chosen theme ignores the terminal")
	}
}

func TestParseTheme(t *testing.T) {
	for input, want := range map[string]string{
		"":               ThemeAuto,
		"auto":           ThemeAuto,
		" Gruvbox-Dark ": ThemeGruvboxDark,
		"gruvbox-light":  ThemeGruvboxLight,
	} {
		got, err := ParseTheme(input)
		assert.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}
	_, err := ParseTheme("solarized")
	assert.ErrorContains(t, err, "available: auto, gruvbox-dark, gruvbox-light")
}

func TestPlayPauseShowsTheChangeAndSendsOnce(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.hold = true
	h.press("space")
	assert.False(t, h.m.playback.Playing, "shown before Spotify confirms")
	assert.Contains(t, h.view(), "⏸ Paused")
	assert.Contains(t, h.view(), "Pausing…")

	// A read that started before the write must not undo it.
	h.send(statusMsg{gen: h.m.writeGen - 1, playback: h.player.status})
	assert.False(t, h.m.playback.Playing)

	h.release()
	require.Len(t, h.player.sent, 1)
	assert.Equal(t, "PUT /me/player/pause?", requestQuery(h.player.sent[0]))
	assert.Equal(t, settleDelay, h.lastPoll(), "reads again once Connect settles")

	h.player.status.Playing = false
	h.poll()
	h.press("space")
	require.Len(t, h.player.sent, 2)
	assert.Equal(t, "PUT /me/player/play?", requestQuery(h.player.sent[1]))
	assert.True(t, h.m.playback.Playing)
}

func TestPollingSurvivesAReadThatOverlapsAWrite(t *testing.T) {
	h := newHarness(t, playing(), nil)
	// A scheduled read starts, then a write starts and finishes before the
	// read returns.
	h.hold = true
	h.poll()
	read := h.held
	h.held = nil
	h.press("space")
	h.release()
	h.send(pollMsg{gen: h.m.pollGen}) // The settle poll finds the read busy.
	h.timers = nil
	calls := h.player.statusCalls
	h.hold = false
	for _, cmd := range read {
		h.run(cmd)
	}
	assert.False(t, h.m.statusBusy)
	assert.Equal(t, calls+1, h.player.statusCalls)
	assert.Equal(t, settleDelay, h.lastPoll(), "polling continues")
	h.poll()
	assert.Equal(t, calls+2, h.player.statusCalls)
}

func TestRepeatedVolumeAndSeekSendOnlyTheLatest(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.hold = true
	h.press("+", "+", "+", "right", "right")
	assert.Equal(t, 70, h.m.playback.Device.Volume)
	assert.Contains(t, h.view(), "vol 70%")
	assert.Equal(t, 103*time.Second, h.m.progress())
	h.release()
	var got []string
	for _, r := range h.player.sent {
		got = append(got, requestQuery(r))
	}
	assert.Equal(t, []string{
		"PUT /me/player/volume?volume_percent=60",
		"PUT /me/player/volume?volume_percent=70",
		"PUT /me/player/seek?position_ms=103000",
	}, got)
}

func TestSeekAndVolumeStayInRange(t *testing.T) {
	p := playing()
	p.status.Progress = 220 * time.Second
	p.status.Device.Volume = 98
	h := newHarness(t, p, nil)
	h.press("right", "+")
	p.status.Progress = 4 * time.Second
	p.status.Device.Volume = 3
	h.poll()
	h.press("left", "-")
	var got []string
	for _, r := range h.player.sent {
		got = append(got, requestQuery(r))
	}
	assert.Equal(t, []string{
		"PUT /me/player/seek?position_ms=224000",
		"PUT /me/player/volume?volume_percent=100",
		"PUT /me/player/seek?position_ms=0",
		"PUT /me/player/volume?volume_percent=0",
	}, got)

	p.status.Device.Volume = -1
	h.poll()
	h.press("+")
	assert.Len(t, h.player.sent, 4)
	assert.Contains(t, h.view(), "doesn't report its volume")
}

func TestShuffleAndRepeat(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.press("s", "r")
	assert.Contains(t, h.view(), "shuffle on · repeat all")
	h.press("r")
	assert.Contains(t, h.view(), "repeat one")
	h.press("r")
	var got []string
	for _, r := range h.player.sent {
		got = append(got, requestQuery(r))
	}
	assert.Equal(t, []string{
		"PUT /me/player/shuffle?state=true",
		"PUT /me/player/repeat?state=context",
		"PUT /me/player/repeat?state=track",
		"PUT /me/player/repeat?state=off",
	}, got)
}

func TestNextShowsTheQueuedTrack(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.hold = true
	h.press("n")
	assert.Equal(t, "Second", h.m.playback.Item.Name)
	assert.Equal(t, time.Duration(0), h.m.progress())
	assert.Equal(t, []string{"Third"}, []string{h.m.queueTab().entries[0].Name})
	h.release()
	require.Len(t, h.player.sent, 1)
	assert.Equal(t, "POST /me/player/next?", requestQuery(h.player.sent[0]))

	// Skipping changes the queue, so the next read reloads it.
	h.player.status.Item = &h.player.queue[0]
	h.player.queue = h.player.queue[1:]
	h.poll()
	assert.Equal(t, 2, h.player.queueCalls)
}

func TestFailedWriteRestoresReportedState(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	p.sendErr = errors.New("Connect target unavailable; check 'spotplay devices'")
	h.hold = true
	h.press("space", "+")
	assert.False(t, h.m.playback.Playing)
	h.release()
	require.Len(t, p.sent, 1, "later writes assumed the failed one worked")
	assert.True(t, h.m.playback.Playing, "shows what Spotify last reported")
	assert.Equal(t, 55, h.m.playback.Device.Volume)
	assert.Contains(t, h.view(), "Connect target unavailable")
	assert.Empty(t, h.m.writes)
}

func TestTooManyQueuedWrites(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.hold = true
	h.press("n", "n", "n", "n", "n")
	assert.Len(t, h.m.writes, maxQueuedWrites)
	assert.Contains(t, h.view(), "Still sending earlier changes")
	h.release()
	assert.Len(t, h.player.sent, maxQueuedWrites)
}

func TestRateLimitPausesPolling(t *testing.T) {
	p := playing()
	h := newHarness(t, p, nil)
	p.statusErr = errors.New("Spotify HTTP 429: API rate limit exceeded; retry after 30 seconds")
	h.cooldown = h.clock.Add(30 * time.Second)
	h.poll()
	assert.Equal(t, 31*time.Second, h.lastPoll())
	assert.Contains(t, h.view(), "updates resume in 30s")

	calls := p.statusCalls
	h.send(pollMsg{gen: h.m.pollGen})
	assert.Equal(t, calls, p.statusCalls, "no reads during the cooldown")

	h.clock = h.cooldown.Add(time.Second)
	p.statusErr = nil
	h.poll()
	assert.Equal(t, calls+1, p.statusCalls)
	assert.NotContains(t, h.view(), "rate limit")
}

func TestStatusNoticeAndErrorsAreShown(t *testing.T) {
	p := playing()
	p.notice = "showing playback without track details: PersistedQueryNotFound"
	h := newHarness(t, p, nil)
	assert.Contains(t, h.view(), "without track details")
	h.clock = h.clock.Add(messageTTL)
	assert.NotContains(t, h.view(), "without track details", "messages expire")

	h = newHarness(t, &fakePlayer{statusErr: errors.New("Spotify Connect HTTP 401: session or command not authorized")}, nil)
	assert.Contains(t, h.view(), "Can't reach Spotify")
	assert.Contains(t, h.view(), "not authorized")
	assert.Equal(t, pollIdle, h.lastPoll())
}

func TestDevicePicker(t *testing.T) {
	p := playing()
	p.devices = []device{
		{ID: "car", Name: "Car", Type: "Automobile", Restricted: true, Volume: -1},
		{ID: "kitchen", Name: "Kitchen", Type: "Speaker", Active: true, Volume: 55},
		{ID: "desk", Name: "Desk", Type: "Computer", Volume: 100},
	}
	h := newHarness(t, p, nil)
	h.press("D")
	require.Equal(t, 1, p.devicesCalls)
	assert.Equal(t, 1, h.m.deviceCursor, "starts at the active device")
	view := h.view()
	for _, want := range []string{"Devices", "› ● Kitchen  Speaker · 55%", "Desk  Computer · 100%", "can't be controlled", "enter play here"} {
		assert.Contains(t, view, want)
	}

	h.press("k", "k", "enter")
	assert.Empty(t, p.sent, "restricted devices can't be chosen")
	assert.Contains(t, h.view(), "Car can't be controlled remotely")

	h.press("j", "j", "j", "enter")
	require.Len(t, p.sent, 1)
	assert.Equal(t, "PUT", p.sent[0].Method)
	assert.Equal(t, "/me/player", p.sent[0].Path)
	assert.Equal(t, map[string]any{"device_ids": []string{"desk"}}, p.sent[0].Body)
	assert.Equal(t, overlayNone, h.m.overlay)
	assert.Contains(t, h.view(), "on Desk")

	h.press("D", "esc")
	assert.Equal(t, overlayNone, h.m.overlay)
	h.press("D", "d", "u", "G")
	assert.Equal(t, overlayDevices, h.m.overlay, "paging keys don't close the picker")
	assert.Zero(t, h.m.queueTab().cursor, "or move the list behind it")
	h.press("D")
	assert.Equal(t, overlayNone, h.m.overlay)
}

func TestHelpAndQuit(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.press("?")
	assert.Contains(t, h.view(), "Keys")
	assert.Contains(t, h.view(), "volume down")
	h.press("?")
	assert.Contains(t, h.view(), "Up next")

	_, cmd := h.m.Update(keyPress("q"))
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())
}

func TestSmallTerminal(t *testing.T) {
	h := newHarness(t, playing(), nil)
	h.send(tea.WindowSizeMsg{Width: 30, Height: 10})
	assert.Contains(t, h.view(), "Make the terminal at least 40×12")
	h.send(tea.WindowSizeMsg{Width: 50, Height: 14})
	view := h.view()
	assert.Contains(t, view, "Song Title")
	for _, line := range strings.Split(h.m.View().Content, "\n") {
		assert.LessOrEqual(t, ansi.StringWidth(line), 50)
	}
}
