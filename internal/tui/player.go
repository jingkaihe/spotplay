package tui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"spotplay/internal/commands"
	"spotplay/internal/spotify"
	"spotplay/internal/tui/termimage"
)

// player is what the TUI needs from spotplay. Tests replace it.
type player interface {
	// Status returns nil when nothing is playing, and a notice when Spotify
	// answered without some details, e.g. track names.
	Status(context.Context) (*playback, string, error)
	Queue(context.Context) ([]item, string, error)
	Devices(context.Context) ([]device, error)
	// Read runs a read-only command, such as Read(ctx, "album", "tracks",
	// "--", uri), and returns what 'spotplay --json' would print.
	Read(ctx context.Context, args ...string) ([]byte, error)
	// Send performs a write once. It is never retried: Spotify may have
	// accepted it even if the reply was lost.
	Send(context.Context, commands.Request) error
	Cover(context.Context, string) ([]byte, error)
}

type playback struct {
	Device   device
	Item     *item
	Progress time.Duration
	Playing  bool
	Shuffle  bool
	Repeat   string // off, context or track
}

type device struct {
	ID, Name, Type string
	Active         bool
	Restricted     bool
	Volume         int // -1 when the device doesn't report it
}

// item is a track, episode, album, artist or playlist.
type item struct {
	URI, Type, Name string
	Artists         []string
	ArtistURIs      []string // parallel to Artists; empty when unknown
	Album, AlbumURI string
	ShowURI         string // an episode's podcast
	Released        string // an episode's release date, YYYY-MM-DD
	Duration        time.Duration
	Images          []artwork
	// Detail describes albums, playlists and podcasts, e.g. "2026 · Single".
	Detail string
}

type artwork struct {
	URL           string
	Width, Height int
}

// The JSON below is what 'spotplay --json' prints: the Web API shape, which
// the cookie login's Connect and catalog backends reproduce.

type imageJSON struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type namedJSON struct {
	URI         string      `json:"uri"`
	Name        string      `json:"name"`
	DisplayName string      `json:"display_name"`
	Images      []imageJSON `json:"images"`
}

type itemJSON struct {
	URI         string      `json:"uri"`
	Type        string      `json:"type"`
	Name        string      `json:"name"`
	DurationMS  int64       `json:"duration_ms"`
	Artists     []namedJSON `json:"artists"`
	Album       namedJSON   `json:"album"`
	Show        namedJSON   `json:"show"`
	Owner       namedJSON   `json:"owner"`
	Images      []imageJSON `json:"images"`
	AlbumType   string      `json:"album_type"`
	ReleaseDate string      `json:"release_date"`
	Publisher   string      `json:"publisher"`
	// Web API playlist pages wrap their entries.
	Track *itemJSON `json:"track"`
	Item  *itemJSON `json:"item"`
}

type deviceJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	IsActive      bool   `json:"is_active"`
	IsRestricted  bool   `json:"is_restricted"`
	VolumePercent *int   `json:"volume_percent"`
}

type statusJSON struct {
	Device       deviceJSON `json:"device"`
	Item         *itemJSON  `json:"item"`
	ProgressMS   int64      `json:"progress_ms"`
	IsPlaying    bool       `json:"is_playing"`
	ShuffleState bool       `json:"shuffle_state"`
	RepeatState  string     `json:"repeat_state"`
}

func (j deviceJSON) device() device {
	d := device{
		ID:         j.ID,
		Name:       clean(j.Name),
		Type:       deviceType(j.Type),
		Active:     j.IsActive,
		Restricted: j.IsRestricted,
		Volume:     -1,
	}
	if j.VolumePercent != nil && *j.VolumePercent >= 0 && *j.VolumePercent <= 100 {
		d.Volume = *j.VolumePercent
	}
	return d
}

// deviceType turns Connect's CAST_VIDEO or the Web API's CastVideo style
// names into readable text, e.g. Cast video.
func deviceType(raw string) string {
	runes := []rune(strings.ToLower(strings.ReplaceAll(clean(raw), "_", " ")))
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func (j *itemJSON) item() *item {
	if j != nil && j.URI == "" {
		if j.Track != nil {
			return j.Track.item()
		}
		if j.Item != nil {
			return j.Item.item()
		}
	}
	if j == nil || j.URI == "" {
		return nil
	}
	kind := j.Type
	if parts := strings.Split(j.URI, ":"); len(parts) == 3 && parts[0] == "spotify" {
		kind = parts[1]
	}
	it := &item{
		URI:      j.URI,
		Type:     kind,
		Name:     clean(j.Name),
		Album:    clean(j.Album.Name),
		AlbumURI: j.Album.URI,
		Duration: time.Duration(max(0, j.DurationMS)) * time.Millisecond,
	}
	for _, artist := range j.Artists {
		if name := clean(artist.Name); name != "" {
			it.Artists = append(it.Artists, name)
			it.ArtistURIs = append(it.ArtistURIs, artist.URI)
		}
	}
	if len(it.Artists) == 0 && j.Show.Name != "" {
		it.Artists = []string{clean(j.Show.Name)} // Podcast episodes.
	}
	switch kind {
	case "episode":
		it.ShowURI, it.Released = j.Show.URI, clean(j.ReleaseDate)
	case "show":
		if publisher := clean(j.Publisher); publisher != "" {
			it.Artists = []string{publisher}
		}
		it.Detail = "Podcast"
	case "playlist":
		if owner := clean(cmp.Or(j.Owner.DisplayName, j.Owner.Name)); owner != "" {
			it.Detail = "by " + owner
		}
	case "album":
		year, _, _ := strings.Cut(j.ReleaseDate, "-")
		it.Detail = strings.Join(slices.DeleteFunc([]string{clean(year), albumType(j.AlbumType)}, func(s string) bool { return s == "" }), " · ")
	}
	for _, images := range [][]imageJSON{j.Album.Images, j.Images, j.Show.Images} {
		for _, img := range images {
			if strings.HasPrefix(img.URL, "https://") {
				it.Images = append(it.Images, artwork{URL: img.URL, Width: img.Width, Height: img.Height})
			}
		}
		if len(it.Images) > 0 {
			break
		}
	}
	return it
}

// isNull reports an empty reply: the Web API answers 204 and Connect null
// when nothing is playing.
func isNull(data []byte) bool {
	data = bytes.TrimSpace(data)
	return len(data) == 0 || bytes.Equal(data, []byte("null"))
}

func parseStatus(data []byte) (*playback, error) {
	if isNull(data) {
		return nil, nil
	}
	var j statusJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, errors.New("Spotify returned an unreadable player state")
	}
	repeat := j.RepeatState
	if repeat != "track" && repeat != "context" {
		repeat = "off"
	}
	return &playback{
		Device:   j.Device.device(),
		Item:     j.Item.item(),
		Progress: time.Duration(max(0, j.ProgressMS)) * time.Millisecond,
		Playing:  j.IsPlaying,
		Shuffle:  j.ShuffleState,
		Repeat:   repeat,
	}, nil
}

func parseQueue(data []byte) ([]item, error) {
	if isNull(data) {
		return nil, nil
	}
	var j struct {
		Queue []*itemJSON `json:"queue"`
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, errors.New("Spotify returned an unreadable queue")
	}
	var items []item
	for _, entry := range j.Queue {
		if it := entry.item(); it != nil {
			items = append(items, *it)
		}
	}
	return items, nil
}

// parsePage reads the entries of a list command: a page ({"items": [...]}),
// a search result ({"tracks": {"items": [...]}}) or 'artist top'
// ({"artist": {...}, "tracks": [...]}). more reports a further page.
func parsePage(data []byte) (items []item, more bool, err error) {
	if isNull(data) {
		return nil, false, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false, errors.New("Spotify returned an unreadable list")
	}
	type page struct {
		Items []*itemJSON     `json:"items"`
		Next  json.RawMessage `json:"next"`
	}
	var p page
	switch {
	case top["items"] != nil:
		err = json.Unmarshal(data, &p)
	case len(top) == 2 && top["artist"] != nil:
		err = json.Unmarshal(top["tracks"], &p.Items)
	case len(top) == 1:
		for _, section := range top {
			err = json.Unmarshal(section, &p)
		}
	default:
		err = errors.New("unexpected shape")
	}
	if err != nil {
		return nil, false, errors.New("Spotify returned an unreadable list")
	}
	for _, entry := range p.Items {
		if it := entry.item(); it != nil {
			items = append(items, *it)
		}
	}
	// Pathfinder marks a next page with true, the Web API with its URL.
	next := string(bytes.TrimSpace(p.Next))
	more = next != "" && next != "null" && next != "false" && next != `""`
	return items, more, nil
}

func albumType(kind string) string {
	switch strings.ToLower(kind) {
	case "single":
		return "Single"
	case "compilation":
		return "Compilation"
	case "ep":
		return "EP"
	case "album":
		return "Album"
	}
	return ""
}

func parseDevices(data []byte) ([]device, error) {
	if isNull(data) {
		return nil, nil
	}
	var j struct {
		Devices []deviceJSON `json:"devices"`
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, errors.New("Spotify returned an unreadable device list")
	}
	devices := make([]device, 0, len(j.Devices))
	for _, d := range j.Devices {
		if d.ID != "" {
			devices = append(devices, d.device())
		}
	}
	return devices, nil
}

// clean keeps remote text on one line, so it can't break the layout or
// smuggle terminal escape sequences.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

// spotifyPlayer drives Spotify exactly as the CLI commands do, including the
// shared rate-limit cooldown. The TUI needs the cookie login, whose backends
// "auto" always picks.
type spotifyPlayer struct {
	http *http.Client
}

func newSpotifyPlayer() spotifyPlayer {
	return spotifyPlayer{
		http: &http.Client{
			Timeout: coverFetchTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || len(via) >= 3 {
					return errors.New("refusing cover art redirect")
				}
				return nil
			},
		},
	}
}

func (p spotifyPlayer) read(ctx context.Context, args ...string) ([]byte, string, error) {
	r, err := commands.Build(args...)
	if err != nil {
		return nil, "", err
	}
	if r.Method != http.MethodGet {
		return nil, "", fmt.Errorf("%s is not a read", strings.Join(args, " "))
	}
	var notices bytes.Buffer
	data, err := spotify.Execute(ctx, r, "auto", false, &notices)
	return data, lastNotice(notices.String()), err
}

func (p spotifyPlayer) Read(ctx context.Context, args ...string) ([]byte, error) {
	data, _, err := p.read(ctx, args...)
	return data, err
}

func lastNotice(notices string) string {
	lines := strings.Split(strings.TrimSpace(notices), "\n")
	return clean(strings.TrimPrefix(lines[len(lines)-1], "spotplay: "))
}

func (p spotifyPlayer) Status(ctx context.Context) (*playback, string, error) {
	data, notice, err := p.read(ctx, "status")
	if err != nil {
		return nil, "", err
	}
	pb, err := parseStatus(data)
	return pb, notice, err
}

func (p spotifyPlayer) Queue(ctx context.Context) ([]item, string, error) {
	data, notice, err := p.read(ctx, "queue")
	if err != nil {
		return nil, "", err
	}
	items, err := parseQueue(data)
	return items, notice, err
}

func (p spotifyPlayer) Devices(ctx context.Context) ([]device, error) {
	data, _, err := p.read(ctx, "devices")
	if err != nil {
		return nil, err
	}
	return parseDevices(data)
}

func (p spotifyPlayer) Send(ctx context.Context, r commands.Request) error {
	_, err := spotify.Execute(ctx, r, "auto", false, io.Discard)
	return err
}

const (
	coverFetchTimeout = 15 * time.Second
	maxCoverBytes     = 8 << 20
)

// Cover downloads artwork from Spotify's image CDN. It sends no credentials.
func (p spotifyPlayer) Cover(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, errors.New("cover art URL is not an https link")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := p.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cover art download failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cover art HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxCoverBytes+1))
	if err != nil {
		return nil, errors.New("cover art download failed")
	}
	if len(data) > maxCoverBytes {
		return nil, errors.New("cover art is too large")
	}
	if _, _, err := termimage.Size(data); err != nil {
		return nil, err
	}
	return data, nil
}
