package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

// connectStatus is 'spotplay --json status' with the cookie login: a Connect
// snapshot whose track details came from the catalog.
const connectStatus = `{
  "device": {"id": "kitchen", "name": "Kitchen", "type": "SPEAKER", "is_active": true, "is_restricted": false, "volume_percent": 55},
  "item": {
    "uri": "spotify:track:2stkLJ0JNcXkIRDNF3ld6c", "type": "track", "id": "2stkLJ0JNcXkIRDNF3ld6c",
    "name": "Song\u001b[31m title", "duration_ms": 225000, "explicit": false,
    "artists": [{"name": "Artist A", "uri": "spotify:artist:a"}, {"name": "Artist B"}],
    "album": {
      "name": "The Album", "uri": "spotify:album:x",
      "images": [
        {"url": "https://i.scdn.co/image/large", "width": 640, "height": 640},
        {"url": "https://i.scdn.co/image/medium", "width": 300, "height": 300},
        {"url": "http://insecure.example/image", "width": 999, "height": 999}
      ]
    }
  },
  "progress_ms": 83000,
  "is_playing": true,
  "shuffle_state": true,
  "repeat_state": "context"
}`

// webEpisode is the public Web API's reply for a podcast episode.
const webEpisode = `{
  "device": {"id": "phone", "name": "Phone", "type": "Smartphone", "is_active": true, "volume_percent": null},
  "item": {
    "uri": "spotify:episode:e", "type": "episode", "name": "Episode 1", "duration_ms": 3725000,
    "images": [{"url": "https://i.scdn.co/image/episode", "width": 640, "height": 640}],
    "show": {"name": "The Show", "images": [{"url": "https://i.scdn.co/image/show", "width": 640, "height": 640}]}
  },
  "progress_ms": 0,
  "is_playing": false,
  "shuffle_state": false,
  "repeat_state": "unexpected"
}`

func TestParseStatus(t *testing.T) {
	pb, err := parseStatus([]byte(connectStatus))
	require.NoError(t, err)
	require.NotNil(t, pb)
	require.NotNil(t, pb.Item)
	assert.Equal(t, device{ID: "kitchen", Name: "Kitchen", Type: "Speaker", Active: true, Volume: 55}, pb.Device)
	assert.Equal(t, "Song [31m title", pb.Item.Name, "control characters are removed")
	assert.Equal(t, []string{"Artist A", "Artist B"}, pb.Item.Artists)
	assert.Equal(t, "The Album", pb.Item.Album)
	assert.Equal(t, 225*time.Second, pb.Item.Duration)
	assert.Equal(t, []artwork{
		{URL: "https://i.scdn.co/image/large", Width: 640, Height: 640},
		{URL: "https://i.scdn.co/image/medium", Width: 300, Height: 300},
	}, pb.Item.Images, "only https artwork is kept")
	assert.Equal(t, 83*time.Second, pb.Progress)
	assert.True(t, pb.Playing)
	assert.True(t, pb.Shuffle)
	assert.Equal(t, "context", pb.Repeat)

	pb, err = parseStatus([]byte(webEpisode))
	require.NoError(t, err)
	require.NotNil(t, pb.Item)
	assert.Equal(t, -1, pb.Device.Volume, "a null volume is unknown, not muted")
	assert.Equal(t, []string{"The Show"}, pb.Item.Artists)
	assert.Equal(t, "https://i.scdn.co/image/episode", coverURL(pb.Item))
	assert.False(t, pb.Playing)
	assert.Equal(t, "off", pb.Repeat)
}

func TestParseEmptyReplies(t *testing.T) {
	for _, data := range []string{"", "  ", "null", "null\n"} {
		pb, err := parseStatus([]byte(data))
		assert.NoError(t, err, "%q", data)
		assert.Nil(t, pb, "%q", data)
		items, err := parseQueue([]byte(data))
		assert.NoError(t, err, "%q", data)
		assert.Empty(t, items, "%q", data)
	}
	_, err := parseStatus([]byte("{"))
	assert.ErrorContains(t, err, "unreadable player state")
}

func TestParseQueueAndDevices(t *testing.T) {
	items, err := parseQueue([]byte(`{"currently_playing": null, "queue": [
		{"uri": "spotify:track:one", "type": "track", "name": "One", "duration_ms": 1000},
		{"uri": "", "name": "delimiter"},
		null,
		{"uri": "spotify:episode:two", "type": "episode", "name": "Two", "show": {"name": "Show"}}
	]}`))
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "One", items[0].Name)
	assert.Equal(t, []string{"Show"}, items[1].Artists)

	devices, err := parseDevices([]byte(`{"devices": [
		{"id": "a", "name": "Desk", "type": "CAST_VIDEO", "is_active": true, "volume_percent": 101},
		{"id": "", "name": "No ID"},
		{"id": "b", "name": "Car", "type": "automobile", "is_restricted": true, "volume_percent": 0}
	]}`))
	require.NoError(t, err)
	assert.Equal(t, []device{
		{ID: "a", Name: "Desk", Type: "Cast video", Active: true, Volume: -1},
		{ID: "b", Name: "Car", Type: "Automobile", Restricted: true, Volume: 0},
	}, devices)
}

func TestCoverURLPicksLargest(t *testing.T) {
	assert.Empty(t, coverURL(nil))
	assert.Empty(t, coverURL(&item{}))
	it := &item{Images: []artwork{{URL: "https://s", Width: 64}, {URL: "https://l", Width: 640}, {URL: "https://m", Width: 300}}}
	assert.Equal(t, "https://l", coverURL(it))
	assert.Equal(t, "https://first", coverURL(&item{Images: []artwork{{URL: "https://first"}, {URL: "https://second"}}}))
}

func TestLastNotice(t *testing.T) {
	assert.Empty(t, lastNotice(""))
	assert.Equal(t, "showing playback without track details: boom",
		lastNotice("spotplay: earlier\nspotplay: showing playback without track details: boom\n"))
}

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x80, A: 0xff})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestSpotifyPlayerCover(t *testing.T) {
	art := testPNG(t, 8, 8)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"), "cover requests carry no credentials")
		switch r.URL.Path {
		case "/art":
			_, _ = w.Write(art)
		case "/text":
			_, _ = w.Write([]byte("not an image"))
		case "/huge":
			_, _ = w.Write(make([]byte, maxCoverBytes+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := newSpotifyPlayer("auto")
	p.http.Transport = server.Client().Transport

	data, err := p.Cover(t.Context(), server.URL+"/art")
	require.NoError(t, err)
	assert.Equal(t, art, data)
	for path, want := range map[string]string{
		"/text":    "unsupported image format",
		"/huge":    "too large",
		"/missing": "HTTP 404",
	} {
		_, err := p.Cover(t.Context(), server.URL+path)
		assert.ErrorContains(t, err, want, path)
	}
	for _, address := range []string{"http://i.scdn.co/image/x", "https://user@i.scdn.co/x", "not a url", ""} {
		_, err := p.Cover(t.Context(), address)
		assert.ErrorContains(t, err, "not an https link", address)
	}
}

func TestSpotifyPlayerUsesTheCLIBackend(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	p := newSpotifyPlayer("auto")
	_, _, err := p.Status(t.Context())
	assert.ErrorContains(t, err, "not signed in")
	_, _, err = p.Queue(t.Context())
	assert.ErrorContains(t, err, "not signed in")
	_, err = p.Devices(t.Context())
	assert.ErrorContains(t, err, "not signed in")
}
