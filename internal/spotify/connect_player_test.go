package spotify

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func playerFixture(t *testing.T) objectMap {
	t.Helper()
	var cluster objectMap
	const snapshot = `{
  "active_device_id": "desk",
  "devices": {
    "desk": {
      "device_name": "Studio",
      "device_type": "computer",
      "volume": 32768
    },
    "pocket": {
      "name": "Portable",
      "device_type": "smartphone",
      "volume_percent": 0
    },
    "hobs_controller": {
      "name": "Observer registration"
    },
    "controller": {
      "name": "Hidden controller",
      "capabilities": {
        "hidden": true
      }
    },
    "bad/path": {
      "name": "Unusable ID"
    }
  },
  "player_state": {
    "is_playing": true,
    "is_paused": true,
    "position_as_of_timestamp": "12000",
    "options": {
      "shuffling_context": true,
      "repeating_context": true
    },
    "play_origin": {
      "device_identifier": "pocket"
    },
    "track": {
      "uri": "spotify:track:first",
      "metadata": {
        "title": "First piece",
        "artist_name:2": "Cello",
        "artist_name": "Piano",
        "duration": "63000"
      }
    },
    "next_tracks": [
      {
        "uri": "spotify:delimiter"
      },
      {
        "track": {
          "uri": "spotify:episode:second",
          "metadata": {
            "title": "Second piece",
            "show_name": "Broadcast"
          }
        }
      }
    ]
  }
}`
	require.NoError(t, json.Unmarshal([]byte(snapshot), &cluster))
	return cluster
}

func playerFixtureRequest(t *testing.T, cli string) commands.Request {
	t.Helper()
	r, err := testutil.BuildRequest(strings.Fields(cli))
	require.NoError(t, err)
	return r
}

// Run the actual CLI request builder and capture the one call made by the adapter.
func sentPlayerPayload(t *testing.T, cli, wantMethod, wantPath string) objectMap {
	t.Helper()
	s := playerSnapshot(playerFixture(t), "controller")
	r := playerFixtureRequest(t, cli)
	var calls int
	var payload objectMap
	send := func(ctx context.Context, method, path string, body any) error {
		calls++
		assert.Same(t, t.Context(), ctx, "command did not use the caller's context")
		assert.Equal(t, wantMethod, method)
		assert.Equal(t, wantPath, path)
		payload = object(body)
		return nil
	}
	data, err := s.handle(t.Context(), r, send)
	require.NoError(t, err)
	require.Equal(t, 1, calls, "mutation calls")
	require.Empty(t, data, "mutation returned data")
	return payload
}

func checkPlayerCommand(t *testing.T, cli, target string, want objectMap) {
	t.Helper()
	path := "/player/command/from/controller/to/" + target
	payload := sentPlayerPayload(t, cli, "POST", path)
	cmd := object(payload["command"])
	require.NotNil(t, cmd, "invalid command envelope: %#v", payload)
	require.Len(t, payload, 1, "invalid command envelope")
	checkPlayerCommandID(t, object(cmd["logging_params"])["command_id"])
	delete(cmd, "logging_params") // Random ID; compare the deterministic part separately.
	assert.Equal(t, want, cmd)
}

func TestConnectPlayerCommands(t *testing.T) {
	for _, tc := range []struct {
		cli, target string
		want        objectMap
	}{
		{"play", "desk", objectMap{"endpoint": "resume"}},
		{"pause --device pocket", "pocket", objectMap{"endpoint": "pause"}},
		{"next", "desk", objectMap{"endpoint": "skip_next"}},
		{"previous", "desk", objectMap{"endpoint": "skip_prev"}},
		{"seek --device pocket 2048", "pocket", objectMap{"endpoint": "seek_to", "value": int64(2048)}},
		{"shuffle on", "desk", objectMap{"endpoint": "set_shuffling_context", "value": true}},
		{"shuffle off", "desk", objectMap{"endpoint": "set_shuffling_context", "value": false}},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			checkPlayerCommand(t, tc.cli, tc.target, tc.want)
		})
	}
}

func TestConnectPlayerRepeat(t *testing.T) {
	for _, tc := range []struct {
		mode           string
		track, context bool
	}{
		{"off", false, false},
		{"track", true, false},
		{"context", false, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			checkPlayerCommand(t, "repeat "+tc.mode, "desk", objectMap{
				"endpoint":          "set_options",
				"repeating_track":   tc.track,
				"repeating_context": tc.context,
			})
		})
	}
}

func TestConnectPlayerVolume(t *testing.T) {
	for _, tc := range []struct {
		cli, target string
		volume      int
	}{
		{"volume 0", "desk", 0},
		{"volume --device pocket 50", "pocket", 32768},
		{"volume 100", "desk", 65535},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			path := "/connect/volume/from/controller/to/" + tc.target
			body := sentPlayerPayload(t, tc.cli, "PUT", path)
			assert.Equal(t, objectMap{"volume": tc.volume}, body)
		})
	}
}

func TestConnectPlayerTransfer(t *testing.T) {
	path := "/connect/transfer/from/controller/to/pocket"
	body := sentPlayerPayload(t, "transfer pocket", "POST", path)
	checkPlayerCommandID(t, body["command_id"])
	delete(body, "command_id")
	want := objectMap{"transfer_options": objectMap{"restore_paused": "restore"}}
	assert.Equal(t, want, body)
}

func TestConnectPlayerPlayURIs(t *testing.T) {
	const id = "1234567890123456789012"
	for _, kind := range []string{"track", "episode", "album", "artist", "playlist"} {
		t.Run(kind, func(t *testing.T) {
			uri := "spotify:" + kind + ":" + id
			want := objectMap{
				"endpoint": "play",
				"context":  objectMap{"uri": uri, "url": "context://" + uri},
			}
			if kind == "track" || kind == "episode" {
				want["options"] = objectMap{"skip_to": objectMap{"track_uri": uri}}
			}
			checkPlayerCommand(t, "play --device pocket "+uri, "pocket", want)
		})
	}
}

func TestConnectPlayerPlayInContext(t *testing.T) {
	const id = "1234567890123456789012"
	for _, kind := range []string{"album", "artist", "playlist"} {
		t.Run(kind, func(t *testing.T) {
			context := "spotify:" + kind + ":" + id
			checkPlayerCommand(t, "play --context "+context+" spotify:episode:"+id, "desk", objectMap{
				"endpoint": "play",
				"context":  objectMap{"uri": context, "url": "context://" + context},
				"options":  objectMap{"skip_to": objectMap{"track_uri": "spotify:episode:" + id}},
			})
		})
	}
	s := playerSnapshot(playerFixture(t), "controller")
	for _, body := range []any{
		objectMap{"offset": objectMap{"uri": "spotify:track:" + id}},
		objectMap{"context_uri": "spotify:album:" + id, "offset": objectMap{"uri": "spotify:album:" + id}},
		objectMap{"context_uri": "spotify:album:" + id, "offset": objectMap{"position": 3}},
	} {
		checkPlayerRejected(t, s, commands.Request{Method: "PUT", Path: "/me/player/play", Body: body})
	}
}

// queueFixture is a Connect snapshot whose upcoming entries came from a queue
// add and from the playing album, shaped like a live cluster.
func queueFixture(t *testing.T) objectMap {
	t.Helper()
	raw := playerFixture(t)
	var player objectMap
	require.NoError(t, json.Unmarshal([]byte(`{
  "is_playing": true,
  "queue_revision": "6850320481869198105",
  "track": {"uri": "spotify:track:aaaaaaaaaaaaaaaaaaaaaa", "uid": "u0", "provider": "context"},
  "prev_tracks": [{"uri": "spotify:track:pppppppppppppppppppppp", "uid": "p1", "provider": "context"}],
  "next_tracks": [
    {"uri": "spotify:track:qqqqqqqqqqqqqqqqqqqqqq", "uid": "q1", "provider": "queue", "metadata": {"is_queued": "true"}},
    {"uri": "spotify:track:bbbbbbbbbbbbbbbbbbbbbb", "uid": "u1", "provider": "context", "metadata": {"provider": "context"}},
    {"uri": "spotify:track:cccccccccccccccccccccc", "uid": "u2", "provider": "context"},
    {"uri": "spotify:track:bbbbbbbbbbbbbbbbbbbbbb", "uid": "u3", "provider": "context"},
    {"uri": "spotify:delimiter", "uid": "d1", "provider": "context"}
  ]
}`), &player))
	raw["player_state"] = player
	return raw
}

func TestConnectPlayerQueueRemove(t *testing.T) {
	s := playerSnapshot(queueFixture(t), "controller")
	r := playerFixtureRequest(t, "queue remove spotify:track:bbbbbbbbbbbbbbbbbbbbbb spotify:track:qqqqqqqqqqqqqqqqqqqqqq")
	var payload objectMap
	send := func(_ context.Context, method, path string, body any) error {
		assert.Equal(t, "POST", method)
		assert.Equal(t, "/player/command/from/controller/to/desk", path)
		payload = object(body)
		return nil
	}
	_, err := s.handle(t.Context(), r, send)
	require.NoError(t, err)
	command := object(payload["command"])
	checkPlayerCommandID(t, object(command["logging_params"])["command_id"])
	delete(command, "logging_params")
	wire, err := json.Marshal(command)
	require.NoError(t, err)
	// Every occurrence goes; the other entries are sent back unchanged.
	assert.JSONEq(t, `{
  "endpoint": "set_queue",
  "queue_revision": "6850320481869198105",
  "prev_tracks": [{"uri": "spotify:track:pppppppppppppppppppppp", "uid": "p1", "provider": "context"}],
  "next_tracks": [
    {"uri": "spotify:track:cccccccccccccccccccccc", "uid": "u2", "provider": "context"},
    {"uri": "spotify:delimiter", "uid": "d1", "provider": "context"}
  ]
}`, string(wire))
}

func TestConnectPlayerQueueRemoveRefusals(t *testing.T) {
	const missing = "queue remove spotify:track:zzzzzzzzzzzzzzzzzzzzzz"
	const present = "queue remove spotify:track:cccccccccccccccccccccc"
	for _, tc := range []struct {
		name, cli string
		edit      func(objectMap)
		want      string
	}{
		{"not queued", missing, func(objectMap) {}, "not in the upcoming queue"},
		{"restricted", present, func(p objectMap) {
			p["restrictions"] = objectMap{"disallow_set_queue_reasons": []any{"ad_playing"}}
		}, "doesn't allow editing its queue (ad_playing)"},
		{"no revision", present, func(p objectMap) { delete(p, "queue_revision") }, "no queue revision"},
		{"numeric revision", present, func(p objectMap) { p["queue_revision"] = 1.0 }, "no queue revision"},
		{"nothing playing", present, func(p objectMap) { clear(p) }, "no queue revision"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := queueFixture(t)
			tc.edit(object(raw["player_state"]))
			s := playerSnapshot(raw, "controller")
			send := func(context.Context, string, string, any) error {
				require.Fail(t, "unexpected send")
				return nil
			}
			_, err := s.handle(t.Context(), playerFixtureRequest(t, tc.cli), send)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestConnectPlayerQueueAdd(t *testing.T) {
	const id = "1234567890123456789012"
	const episode = "spotify:episode:" + id
	for _, tc := range []struct{ cli, target, uri string }{
		{"queue add " + id, "desk", "spotify:track:" + id},
		{"queue add --device pocket " + episode, "pocket", episode},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			checkPlayerCommand(t, tc.cli, tc.target, objectMap{
				"endpoint": "add_to_queue",
				"track":    objectMap{"uri": tc.uri},
			})
		})
	}
}

func checkPlayerCommandID(t *testing.T, value any) {
	t.Helper()
	id, _ := value.(string)
	b, err := hex.DecodeString(id)
	require.NoError(t, err, "bad command id: %q", id)
	require.Len(t, b, 16, "bad command id: %q", id)
}

func checkPlayerRejected(t *testing.T, s playerCluster, r commands.Request) {
	t.Helper()
	// handle calls send synchronously, so stopping the test here is safe.
	send := func(context.Context, string, string, any) error {
		require.Failf(t, "unexpected send", "%s %s", r.Method, r.Path)
		return nil
	}
	_, err := s.handle(t.Context(), r, send)
	assert.Error(t, err, "accepted invalid request: %#v", r)
}

func TestConnectPlayerRejectsUnsafeRoutes(t *testing.T) {
	raw := playerFixture(t)
	devices := object(raw["devices"])
	devices["offline"] = objectMap{"is_offline": true}
	devices["restricted"] = objectMap{"is_restricted": true}
	invalidTargets := []string{
		"", "/", "a/b", "bad%2fpath", "query?", "hash#", ".", "..", "two words", "bad\\id", "\n",
		"controller", "hobs_controller", "unknown", "offline", "restricted",
	}
	for _, id := range invalidTargets {
		t.Run("target "+id, func(t *testing.T) {
			// Membership alone must not make an unsafe path segment valid.
			if id != "unknown" && devices[id] == nil {
				devices[id] = objectMap{}
			}
			s := playerSnapshot(raw, "controller")
			checkPlayerRejected(t, s, commands.Request{
				Method: "POST", Path: "/me/player/next", Query: url.Values{"device_id": {id}},
			})
			checkPlayerRejected(t, s, commands.Request{
				Method: "PUT", Path: "/me/player", Body: objectMap{"device_ids": []string{id}},
			})
		})
	}
	next := playerFixtureRequest(t, "next")
	for _, id := range []string{"", "../controller", "hobs_controller"} {
		checkPlayerRejected(t, playerSnapshot(raw, id), next)
	}
	for _, id := range []string{"", "unknown", "controller", "../desk"} {
		raw["active_device_id"] = id
		checkPlayerRejected(t, playerSnapshot(raw, "controller"), next)
	}
}

func TestConnectPlayerActiveSelectionAndNoReplay(t *testing.T) {
	raw := playerFixture(t)
	delete(raw, "active_device_id")
	devices := object(raw["devices"])
	object(devices["desk"])["is_active_device"] = true
	s := playerSnapshot(raw, "controller")
	require.Equal(t, "desk", s.active, "single flagged active device not recognized")
	// A malformed active ID must not fall back to a flagged device.
	raw["active_device_id"] = 123
	checkPlayerRejected(t, playerSnapshot(raw, "controller"), playerFixtureRequest(t, "next"))
	delete(raw, "active_device_id")

	object(devices["pocket"])["is_active"] = true
	s = playerSnapshot(raw, "controller")
	require.Empty(t, s.active, "ambiguous active device")
	// An explicit known destination still works. An uncertain outcome must not
	// trigger a second command, even to the same target.
	want := errors.New("connection closed after write")
	calls := 0
	send := func(_ context.Context, _, path string, _ any) error {
		calls++
		assert.True(t, strings.HasSuffix(path, "/from/controller/to/pocket"), "wrong route: %s", path)
		return want
	}
	r := playerFixtureRequest(t, "next --device pocket")
	_, err := s.handle(t.Context(), r, send)
	assert.Equal(t, 1, calls)
	assert.ErrorIs(t, err, want)
}

func TestConnectPlayerMalformedRequests(t *testing.T) {
	s := playerSnapshot(playerFixture(t), "controller")
	ambiguousPlay := objectMap{
		"context_uri": nil,
		"uris":        []string{"spotify:track:1234567890123456789012"},
	}
	for _, r := range []commands.Request{
		{Method: "PUT", Path: "/me/player/play", Body: ambiguousPlay},
		{Method: "POST", Path: "/me/player/pause"},
		{Method: "PUT", Path: "/me/player", Body: objectMap{"device_ids": []string{"desk", "pocket"}}},
		{Method: "PUT", Path: "/me/player/play", Body: objectMap{}},
		{Method: "PUT", Path: "/me/player/play", Body: objectMap{"context_uri": "bad"}},
		{Method: "PUT", Path: "/me/player/seek", Query: url.Values{"position_ms": {"-1"}}},
		{Method: "PUT", Path: "/me/player/volume", Query: url.Values{"volume_percent": {"101"}}},
		{Method: "PUT", Path: "/me/player/repeat", Query: url.Values{"state": {"invalid"}}},
		{Method: "PUT", Path: "/me/player/shuffle", Query: url.Values{"state": {"invalid"}}},
		{Method: "POST", Path: "/me/player/queue"},
	} {
		checkPlayerRejected(t, s, r)
	}
}

func TestConnectPlayerViews(t *testing.T) {
	raw := playerFixture(t)
	s := playerSnapshot(objectMap{"cluster": raw}, "") // readConnect has no local ID.
	for _, tc := range []struct {
		command string
		words   []string
	}{
		{"status", []string{"Paused on Studio", "First piece", "Piano, Cello", "0:12 / 1:03"}},
		{"devices", []string{"desk", "Studio", "active", "pocket", "Portable"}},
		{"queue list", []string{"Now", "First piece", "Second piece", "Broadcast", "spotify:episode:second"}},
	} {
		r := playerFixtureRequest(t, tc.command)
		data, err := s.handle(t.Context(), r, nil)
		require.NoError(t, err, tc.command)
		var out bytes.Buffer
		require.NoError(t, Render(&out, r, data, false), tc.command)
		for _, w := range tc.words {
			assert.Contains(t, out.String(), w, tc.command)
		}
		var m objectMap
		require.NoError(t, json.Unmarshal(data, &m), tc.command)
		switch tc.command {
		case "devices":
			devices := array(m["devices"])
			require.Len(t, devices, 2, "expected two visible devices")
			desk := object(devices[0])
			assert.Equal(t, "desk", desk["id"])
			assert.Equal(t, 50.0, desk["volume_percent"])
			pocket := object(devices[1])
			assert.Equal(t, "pocket", pocket["id"])
			assert.Equal(t, 0.0, pocket["volume_percent"])
		case "status":
			assert.Equal(t, true, m["shuffle_state"])
			assert.Equal(t, "context", m["repeat_state"])
			assert.Equal(t, 12000.0, m["progress_ms"])
		case "queue list":
			assert.Len(t, array(m["queue"]), 1)
		}
	}
}

func TestConnectPlayerProgress(t *testing.T) {
	// Spotify reports the position as of the player's timestamp and the
	// snapshot's own send time; playback advances in between.
	for _, tc := range []struct {
		name   string
		player objectMap
		want   float64
	}{
		{"playing", objectMap{"is_playing": true, "timestamp": "1000", "position_as_of_timestamp": "500"}, 4500},
		{"double speed", objectMap{"is_playing": true, "timestamp": 1000, "position_as_of_timestamp": 0, "playback_speed": 2.0}, 8000},
		{"paused", objectMap{"is_paused": true, "timestamp": "1000", "position_as_of_timestamp": "500"}, 500},
		{"no timestamp", objectMap{"is_playing": true, "position_as_of_timestamp": "500"}, 500},
		{"clock skew", objectMap{"is_playing": true, "timestamp": "9000", "position_as_of_timestamp": "500"}, 500},
		{"past the end", objectMap{"is_playing": true, "timestamp": "0", "position_as_of_timestamp": "0", "duration": "3000"}, 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.player["track"] = objectMap{"uri": "spotify:track:first"}
			raw := objectMap{
				"server_timestamp_ms": "5000",
				"active_device_id":    "desk",
				"devices":             objectMap{"desk": objectMap{"name": "Studio"}},
				"player_state":        tc.player,
			}
			data, err := playerSnapshot(raw, "").handle(t.Context(), playerFixtureRequest(t, "status"), nil)
			require.NoError(t, err)
			var m objectMap
			require.NoError(t, json.Unmarshal(data, &m))
			assert.Equal(t, tc.want, m["progress_ms"])
		})
	}
}

func TestConnectPlayerEmptyViews(t *testing.T) {
	empty := playerSnapshot(nil, "")
	for command, want := range map[string]string{
		"status":  "null",
		"devices": `{"devices":[]}`,
		"queue":   `{"currently_playing":null,"queue":[]}`,
	} {
		data, err := empty.handle(t.Context(), playerFixtureRequest(t, command), nil)
		assert.NoError(t, err, "empty %s", command)
		assert.Equal(t, want, string(data), "empty %s", command)
	}
}

func TestConnectPlayerPlaybackFlags(t *testing.T) {
	for _, tc := range []struct {
		player objectMap
		want   bool
	}{
		{objectMap{"is_playing": true, "is_paused": true}, false},
		{objectMap{"is_playing": false, "is_paused": false}, false},
		{objectMap{"is_playing": true}, true},
		{objectMap{"is_paused": false}, true},
		{objectMap{}, false},
	} {
		assert.Equal(t, tc.want, playerIsPlaying(tc.player), "flags %v", tc.player)
	}
}

func TestConnectPlayerLifecycle(t *testing.T) {
	failure := errors.New("snapshot unavailable")
	for _, tc := range []struct {
		cli       string
		openErr   error
		wantCalls string
	}{
		{"devices", nil, "read close"},
		{"status", nil, "read close"},
		{"queue", nil, "read close"},
		{"pause", nil, "open close"},
		{"devices", failure, "read"},
		{"status", failure, "read"},
		{"queue", failure, "read"},
		{"pause", failure, "open"},
	} {
		t.Run(tc.cli+"/"+tc.wantCalls, func(t *testing.T) {
			var calls []string
			opener := func(name string) playerOpen {
				return func(context.Context, connectAuth) (*connectController, error) {
					calls = append(calls, name)
					if tc.openErr != nil {
						return nil, tc.openErr
					}
					closeController := func() { calls = append(calls, "close") }
					return &connectController{Close: closeController}, nil
				}
			}
			r := playerFixtureRequest(t, tc.cli)
			_, err := runConnectPlayer(t.Context(), connectAuth{}, r, opener("read"), opener("open"))
			assert.Equal(t, tc.wantCalls, strings.Join(calls, " "))
			if tc.openErr != nil {
				assert.ErrorIs(t, err, tc.openErr)
				return
			}
			// Reads work with an empty cluster. A mutation must fail, but still close.
			if tc.cli == "pause" {
				assert.Error(t, err, "mutation unexpectedly succeeded")
			} else {
				require.NoError(t, err)
			}
		})
	}
}
