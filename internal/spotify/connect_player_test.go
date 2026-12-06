package spotify

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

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
	err := json.Unmarshal([]byte(snapshot), &cluster)
	if err != nil {
		t.Fatal(err)
	}
	return cluster
}

func playerFixtureRequest(t *testing.T, cli string) commands.Request {
	t.Helper()
	r, err := testutil.BuildRequest(strings.Fields(cli))
	if err != nil {
		t.Fatal(err)
	}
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
		if ctx != t.Context() {
			t.Error("command did not use the caller's context")
		}
		if method != wantMethod || path != wantPath {
			t.Errorf("sent %s %s; want %s %s", method, path, wantMethod, wantPath)
		}
		payload = object(body)
		return nil
	}
	data, err := s.handle(t.Context(), r, send)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(data) != 0 {
		t.Fatalf("mutation made %d calls and returned %q; want one call and no data", calls, data)
	}
	return payload
}

func checkPlayerCommand(t *testing.T, cli, target string, want objectMap) {
	t.Helper()
	path := "/player/command/from/controller/to/" + target
	payload := sentPlayerPayload(t, cli, "POST", path)
	cmd := object(payload["command"])
	if cmd == nil || len(payload) != 1 {
		t.Fatalf("invalid command envelope: %#v", payload)
	}
	checkPlayerCommandID(t, object(cmd["logging_params"])["command_id"])
	delete(cmd, "logging_params") // Random ID; compare the deterministic part separately.
	if !reflect.DeepEqual(cmd, want) {
		t.Errorf("%s payload = %#v; want %#v", cli, cmd, want)
	}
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
			if !reflect.DeepEqual(body, objectMap{"volume": tc.volume}) {
				t.Errorf("payload = %#v; want volume %d", body, tc.volume)
			}
		})
	}
}

func TestConnectPlayerTransfer(t *testing.T) {
	path := "/connect/transfer/from/controller/to/pocket"
	body := sentPlayerPayload(t, "transfer pocket", "POST", path)
	checkPlayerCommandID(t, body["command_id"])
	delete(body, "command_id")
	want := objectMap{"transfer_options": objectMap{"restore_paused": "restore"}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("transfer payload = %#v; want %#v", body, want)
	}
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
	if err != nil || len(b) != 16 {
		t.Fatalf("bad command id: %q", id)
	}
}

func checkPlayerRejected(t *testing.T, s playerCluster, r commands.Request) {
	t.Helper()
	send := func(context.Context, string, string, any) error {
		t.Fatalf("unexpected send for %s %s", r.Method, r.Path)
		return nil
	}
	if _, err := s.handle(t.Context(), r, send); err == nil {
		t.Errorf("accepted invalid request: %#v", r)
	}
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
	if s.active != "desk" {
		t.Fatal("single flagged active device not recognized")
	}
	// A malformed active ID must not fall back to a flagged device.
	raw["active_device_id"] = 123
	checkPlayerRejected(t, playerSnapshot(raw, "controller"), playerFixtureRequest(t, "next"))
	delete(raw, "active_device_id")

	object(devices["pocket"])["is_active"] = true
	s = playerSnapshot(raw, "controller")
	if s.active != "" {
		t.Fatal("ambiguous active device")
	}
	// An explicit known destination still works. An uncertain outcome must not
	// trigger a second command, even to the same target.
	want := errors.New("connection closed after write")
	calls := 0
	send := func(_ context.Context, _, path string, _ any) error {
		calls++
		if !strings.HasSuffix(path, "/from/controller/to/pocket") {
			t.Errorf("wrong route: %s", path)
		}
		return want
	}
	r := playerFixtureRequest(t, "next --device pocket")
	_, err := s.handle(t.Context(), r, send)
	if calls != 1 || !errors.Is(err, want) {
		t.Errorf("calls=%d err=%v", calls, err)
	}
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
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Render(&out, r, data, false); err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.words {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s missing %q: %s", tc.command, w, &out)
			}
		}
		var m objectMap
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		switch tc.command {
		case "devices":
			devices := array(m["devices"])
			if len(devices) != 2 {
				t.Fatalf("expected two visible devices: %s", data)
			}
			desk := object(devices[0])
			if desk["id"] != "desk" || desk["volume_percent"] != 50.0 {
				t.Errorf("wrong desk device: %#v", desk)
			}
			pocket := object(devices[1])
			if pocket["id"] != "pocket" || pocket["volume_percent"] != 0.0 {
				t.Errorf("wrong pocket device: %#v", pocket)
			}
		case "status":
			if m["shuffle_state"] != true || m["repeat_state"] != "context" || m["progress_ms"] != 12000.0 {
				t.Errorf("wrong player options: %s", data)
			}
		case "queue list":
			if len(array(m["queue"])) != 1 {
				t.Errorf("wrong queue: %s", data)
			}
		}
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
		if err != nil || string(data) != want {
			t.Errorf("empty %s: got %s, %v", command, data, err)
		}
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
		if got := playerIsPlaying(tc.player); got != tc.want {
			t.Errorf("flags %v: playing = %t; want %t", tc.player, got, tc.want)
		}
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
			if got := strings.Join(calls, " "); got != tc.wantCalls {
				t.Errorf("calls = %q; want %q", got, tc.wantCalls)
			}
			if tc.openErr != nil {
				if !errors.Is(err, tc.openErr) {
					t.Errorf("got %v; want snapshot error", err)
				}
				return
			}
			// Reads work with an empty cluster. A mutation must fail, but still close.
			if tc.cli == "pause" && err == nil {
				t.Error("mutation unexpectedly succeeded")
			} else if tc.cli != "pause" && err != nil {
				t.Fatal(err)
			}
		})
	}
}
