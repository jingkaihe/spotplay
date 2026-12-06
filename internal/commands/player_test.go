package commands_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func TestPlayerRequest(t *testing.T) {
	const id = "4uLU6hMCjMI75M1A2tKUQC"
	for _, tc := range []struct {
		command, method, path, view, query, body string
	}{
		{"status", "GET", "/me/player", "status", "", ""},
		{"devices", "GET", "/me/player/devices", "devices", "", ""},
		{"transfer stereo", "PUT", "/me/player", "mutation", "", `{"device_ids":["stereo"]}`},
		{"play", "PUT", "/me/player/play", "mutation", "", ""},
		{"play --device stereo", "PUT", "/me/player/play", "mutation", "device_id=stereo", ""},
		{"play " + id, "PUT", "/me/player/play", "mutation", "", `{"uris":["spotify:track:` + id + `"]}`},
		{"play --device stereo spotify:episode:" + id, "PUT", "/me/player/play", "mutation", "device_id=stereo", `{"uris":["spotify:episode:` + id + `"]}`},
		{"play https://open.spotify.com/album/" + id + "?si=abc", "PUT", "/me/player/play", "mutation", "", `{"context_uri":"spotify:album:` + id + `"}`},
		{"play spotify:artist:" + id, "PUT", "/me/player/play", "mutation", "", `{"context_uri":"spotify:artist:` + id + `"}`},
		{"play spotify:playlist:" + id, "PUT", "/me/player/play", "mutation", "", `{"context_uri":"spotify:playlist:` + id + `"}`},
		{"pause --device stereo", "PUT", "/me/player/pause", "mutation", "device_id=stereo", ""},
		{"next --device stereo", "POST", "/me/player/next", "mutation", "device_id=stereo", ""},
		{"previous --device stereo", "POST", "/me/player/previous", "mutation", "device_id=stereo", ""},
		{"volume 0 --device stereo", "PUT", "/me/player/volume", "mutation", "device_id=stereo&volume_percent=0", ""},
		{"volume 100", "PUT", "/me/player/volume", "mutation", "volume_percent=100", ""},
		{"seek --device stereo 12000", "PUT", "/me/player/seek", "mutation", "device_id=stereo&position_ms=12000", ""},
		{"seek 0", "PUT", "/me/player/seek", "mutation", "position_ms=0", ""},
		{"repeat --device stereo track", "PUT", "/me/player/repeat", "mutation", "device_id=stereo&state=track", ""},
		{"repeat context", "PUT", "/me/player/repeat", "mutation", "state=context", ""},
		{"repeat off", "PUT", "/me/player/repeat", "mutation", "state=off", ""},
		{"shuffle --device stereo on", "PUT", "/me/player/shuffle", "mutation", "device_id=stereo&state=true", ""},
		{"shuffle off", "PUT", "/me/player/shuffle", "mutation", "state=false", ""},
		{"shuffle true", "PUT", "/me/player/shuffle", "mutation", "state=true", ""},
		{"shuffle false", "PUT", "/me/player/shuffle", "mutation", "state=false", ""},
		{"queue", "GET", "/me/player/queue", "queue", "", ""},
		{"queue list", "GET", "/me/player/queue", "queue", "", ""},
		{"queue add " + id, "POST", "/me/player/queue", "mutation", "uri=spotify%3Atrack%3A" + id, ""},
		{"queue add --device stereo https://open.spotify.com/episode/" + id, "POST", "/me/player/queue", "mutation", "device_id=stereo&uri=spotify%3Aepisode%3A" + id, ""},
		{"queue remove spotify:track:" + id + " https://open.spotify.com/episode/" + id, "DELETE", "/me/player/queue", "mutation", "uris=spotify%3Atrack%3A" + id + "%2Cspotify%3Aepisode%3A" + id, ""},
		{"play --context spotify:album:" + id + " spotify:track:" + id, "PUT", "/me/player/play", "mutation", "", `{"context_uri":"spotify:album:` + id + `","offset":{"uri":"spotify:track:` + id + `"}}`},
		{"play --device stereo --context https://open.spotify.com/playlist/" + id + " " + id, "PUT", "/me/player/play", "mutation", "device_id=stereo", `{"context_uri":"spotify:playlist:` + id + `","offset":{"uri":"spotify:track:` + id + `"}}`},
	} {
		t.Run(tc.command, func(t *testing.T) {
			r, err := testutil.BuildRequest(strings.Fields(tc.command))
			require.NoError(t, err)
			assert.Equal(t, tc.method, r.Method)
			assert.Equal(t, tc.path, r.Path)
			assert.Equal(t, tc.view, r.View)
			assert.Equal(t, tc.query, r.Query.Encode())
			var body string // An absent body is distinct from JSON null or {}.
			if r.Body != nil {
				b, err := json.Marshal(r.Body)
				require.NoError(t, err)
				body = string(b)
			}
			assert.Equal(t, tc.body, body)
		})
	}
}

func TestPlayerRequestErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		hint string
	}{
		{nil, "action"},
		{[]string{"stop"}, "unknown"},
		{[]string{"status", "--device", "id"}, "unknown flag: --device"},
		{[]string{"devices", "--device", "id"}, "unknown flag: --device"},
		{[]string{"transfer", "--device", "id"}, "unknown flag: --device"},
		{[]string{"transfer"}, "accepts 1 arg"},
		{[]string{"transfer", "  "}, "device ID"},
		{[]string{"transfer", "one", "two"}, "accepts 1 arg"},
		{[]string{"play", "--device"}, "flag needs an argument: --device"},
		{[]string{"play", "--device="}, "empty device ID"},
		{[]string{"play", "spotify:show:4uLU6hMCjMI75M1A2tKUQC"}, "play:"},
		{[]string{"play", "a", "b"}, "accepts at most 1 arg"},
		{[]string{"next", "extra"}, "unknown command"},
		{[]string{"volume", "--", "-1"}, "0 to 100"},
		{[]string{"volume", "101"}, "0 to 100"},
		{[]string{"volume", "0.5"}, "integer"},
		{[]string{"seek", "--", "-1"}, "nonnegative"},
		{[]string{"seek", "15s"}, "POSITION_MS"},
		{[]string{"repeat", "all"}, "context"},
		{[]string{"shuffle", "random"}, "on or off"},
		{[]string{"queue", "clear"}, "unknown command"},
		{[]string{"queue", "list", "--device", "id"}, "unknown flag: --device"},
		{[]string{"queue", "add"}, "accepts 1 arg"},
		{[]string{"queue", "add", "spotify:album:4uLU6hMCjMI75M1A2tKUQC"}, "queue add:"},
		{[]string{"queue", "remove"}, "expected 1 to 50"},
		{[]string{"queue", "remove", "spotify:album:4uLU6hMCjMI75M1A2tKUQC"}, "item 1"},
		{[]string{"play", "--context", "spotify:album:4uLU6hMCjMI75M1A2tKUQC"}, "--context needs the track"},
		{[]string{"play", "--context", "spotify:album:4uLU6hMCjMI75M1A2tKUQC", "spotify:album:4uLU6hMCjMI75M1A2tKUQC"}, "--context needs the track"},
		{[]string{"play", "--context", "spotify:track:4uLU6hMCjMI75M1A2tKUQC", "4uLU6hMCjMI75M1A2tKUQC"}, "--context: expected"},
		{[]string{"pause", "--context", "x"}, "unknown flag: --context"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			_, err := testutil.BuildRequest(tc.args)
			assert.ErrorContains(t, err, tc.hint)
		})
	}
}

func TestPlayerRequestByNameMatchesCLI(t *testing.T) {
	const id = "4uLU6hMCjMI75M1A2tKUQC"
	for _, command := range []string{
		"status",
		"devices",
		"transfer stereo",
		"play",
		"play spotify:album:" + id,
		"pause",
		"next",
		"previous",
		"volume 55",
		"seek 12000",
		"repeat track",
		"shuffle on",
		"queue",
		"add spotify:track:" + id,
	} {
		t.Run(command, func(t *testing.T) {
			fields := strings.Fields(command)
			got, err := commands.PlayerRequest(fields[0], fields[1:]...)
			require.NoError(t, err)
			cli := fields
			if fields[0] == "add" {
				cli = append([]string{"queue"}, fields...)
			}
			want, err := testutil.BuildRequest(cli)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestPlayerRequestByNameErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		hint string
	}{
		{"stop", nil, "unknown player command"},
		{"list", nil, "unknown player command"},
		{"next", []string{"extra"}, "wrong number of arguments"},
		{"volume", nil, "wrong number of arguments"},
		{"play", []string{"a", "b"}, "wrong number of arguments"},
		{"volume", []string{"101"}, "0 to 100"},
		{"seek", []string{"-1"}, "nonnegative"},
		{"add", []string{"spotify:album:4uLU6hMCjMI75M1A2tKUQC"}, "expected a Spotify URI"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := commands.PlayerRequest(tc.name, tc.args...)
			assert.ErrorContains(t, err, tc.hint)
		})
	}
}
