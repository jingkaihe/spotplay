package main

import (
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
)

const playerHelp = `Playback and Spotify Connect:
  status                             Show current playback
  devices                            List available Connect devices
  transfer DEVICE_ID                 Transfer playback, preserving play/pause state
  play [--device ID] [URI]           Resume, play a track/episode, or start an album/artist/playlist
  pause [--device ID]                Pause playback
  next [--device ID]                 Skip to the next item
  previous [--device ID]             Skip to the previous item
  volume [--device ID] PERCENT       Set volume (0-100)
  seek [--device ID] POSITION_MS     Seek to a nonnegative position in milliseconds
  repeat [--device ID] MODE          Set repeat: off, track, or context
  shuffle [--device ID] STATE        Set shuffle: on or off (also true or false)
  queue [list]                       Show the current playback queue
  queue add [--device ID] URI        Add a track or episode to the queue

URI accepts a Spotify URI, open.spotify.com URL, or bare track ID.
Use IDs from devices; omit --device to target the active device.`

// Endpoints are relative to the parent's /v1 base. Only operations with a
// device_id query parameter accept --device; transfer takes its ID in JSON.
var playerOperations = map[string]struct {
	method, path, view, operand string
	device                      bool
}{
	"status":     {"GET", "/me/player", "status", "", false},
	"devices":    {"GET", "/me/player/devices", "devices", "", false},
	"transfer":   {"PUT", "/me/player", "mutation", "DEVICE_ID", false},
	"play":       {"PUT", "/me/player/play", "mutation", "[URI]", true},
	"pause":      {"PUT", "/me/player/pause", "mutation", "", true},
	"next":       {"POST", "/me/player/next", "mutation", "", true},
	"previous":   {"POST", "/me/player/previous", "mutation", "", true},
	"volume":     {"PUT", "/me/player/volume", "mutation", "PERCENT", true},
	"seek":       {"PUT", "/me/player/seek", "mutation", "POSITION_MS", true},
	"repeat":     {"PUT", "/me/player/repeat", "mutation", "MODE", true},
	"shuffle":    {"PUT", "/me/player/shuffle", "mutation", "STATE", true},
	"queue list": {"GET", "/me/player/queue", "queue", "", false},
	"queue add":  {"POST", "/me/player/queue", "mutation", "URI", true},
}

func playerRequest(args []string) (request, error) {
	if len(args) == 0 {
		return request{}, fmt.Errorf("missing player command\n%s", playerHelp)
	}
	cmd, args := args[0], args[1:]
	if cmd == "queue" {
		switch {
		case len(args) == 0:
			cmd = "queue list"
		case args[0] == "list" || args[0] == "add":
			cmd, args = "queue "+args[0], args[1:]
		default:
			return request{}, fmt.Errorf("usage: queue [list] | queue add [--device ID] URI")
		}
	}
	op, ok := playerOperations[cmd]
	if !ok {
		return request{}, fmt.Errorf("unknown player command %q\n%s", cmd, playerHelp)
	}
	usage := cmd
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	query := url.Values{}
	if op.device {
		usage += " [--device ID]"
		fs.Func("device", "Connect device ID", func(id string) error {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("empty device ID")
			}
			query.Set("device_id", id)
			return nil
		})
	}
	wantArgs := 0
	if op.operand != "" {
		usage += " " + op.operand
		wantArgs = 1
	}
	if err := fs.Parse(args); err != nil {
		return request{}, fmt.Errorf("%w; usage: %s", err, usage)
	}
	if fs.NArg() != wantArgs && !(cmd == "play" && fs.NArg() == 0) {
		return request{}, fmt.Errorf("usage: %s", usage)
	}
	r := request{Method: op.method, Path: op.path, View: op.view}
	arg := fs.Arg(0)
	switch cmd {
	case "transfer":
		if strings.TrimSpace(arg) == "" {
			return request{}, fmt.Errorf("transfer: expected a nonempty Connect device ID")
		}
		r.Body = map[string]any{"device_ids": []string{arg}}
	case "play":
		if fs.NArg() == 0 { // Resume without a JSON body.
			break
		}
		uri, err := spotifyURI(arg, "track", "track", "episode", "album", "artist", "playlist")
		if err != nil {
			return request{}, fmt.Errorf("play: %w", err)
		}
		if strings.HasPrefix(uri, "spotify:track:") || strings.HasPrefix(uri, "spotify:episode:") {
			r.Body = map[string]any{"uris": []string{uri}}
		} else {
			r.Body = map[string]any{"context_uri": uri}
		}
	case "volume":
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n < 0 || n > 100 {
			return request{}, fmt.Errorf("volume: PERCENT must be an integer from 0 to 100")
		}
		query.Set("volume_percent", strconv.FormatInt(n, 10))
	case "seek":
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n < 0 {
			return request{}, fmt.Errorf("seek: POSITION_MS must be a nonnegative integer")
		}
		query.Set("position_ms", strconv.FormatInt(n, 10))
	case "repeat":
		switch arg {
		case "off", "track", "context":
			query.Set("state", arg)
		default:
			return request{}, fmt.Errorf("repeat: MODE must be off, track, or context")
		}
	case "shuffle":
		switch arg {
		case "on", "true":
			query.Set("state", "true")
		case "off", "false":
			query.Set("state", "false")
		default:
			return request{}, fmt.Errorf("shuffle: STATE must be on or off (or true or false)")
		}
	case "queue add":
		uri, err := spotifyURI(arg, "track", "track", "episode")
		if err != nil {
			return request{}, fmt.Errorf("queue add: %w", err)
		}
		query.Set("uri", uri)
	}
	if len(query) != 0 {
		r.Query = query
	}
	return r, nil
}
