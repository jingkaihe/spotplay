package commands

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type playerOperation struct {
	use, short, method, path, view string
	device                         bool
}

var playerOperations = []playerOperation{
	{"status", "Show current playback", "GET", "/me/player", "status", false},
	{"devices", "List available Connect devices", "GET", "/me/player/devices", "devices", false},
	{"transfer DEVICE_ID", "Transfer playback, preserving play/pause state", "PUT", "/me/player", "mutation", false},
	{"play [URI]", "Resume playback or play a track, episode, album, artist, or playlist", "PUT", "/me/player/play", "mutation", true},
	{"pause", "Pause playback", "PUT", "/me/player/pause", "mutation", true},
	{"next", "Skip to the next item", "POST", "/me/player/next", "mutation", true},
	{"previous", "Skip to the previous item", "POST", "/me/player/previous", "mutation", true},
	{"volume PERCENT", "Set volume (0–100)", "PUT", "/me/player/volume", "mutation", true},
	{"seek POSITION_MS", "Seek to a nonnegative position in milliseconds", "PUT", "/me/player/seek", "mutation", true},
	{"repeat MODE", "Set repeat: off, track, or context", "PUT", "/me/player/repeat", "mutation", true},
	{"shuffle STATE", "Set shuffle: on or off (also true or false)", "PUT", "/me/player/shuffle", "mutation", true},
}

var (
	queueList = playerOperation{"list", "Show the current playback queue", "GET", "/me/player/queue", "queue", false}
	queueAdd  = playerOperation{"add URI", "Add a track or episode to the queue", "POST", "/me/player/queue", "mutation", true}
)

func addPlayerCommands(root *cobra.Command, run requestRunner) {
	for _, op := range playerOperations {
		root.AddCommand(newPlayerCommand(op, run))
	}
	queue := queueList
	queue.use = "queue"
	cmd := newPlayerCommand(queue, run)
	cmd.AddCommand(newPlayerCommand(queueList, run), newPlayerCommand(queueAdd, run), newQueueRemoveCommand(run))
	root.AddCommand(cmd)
}

// MaxQueueRemovals bounds one 'queue remove' call.
const MaxQueueRemovals = 50

func newQueueRemoveCommand(run requestRunner) *cobra.Command {
	cmd := requestCommand("remove URI...", "Remove tracks or episodes from the upcoming queue", nil, run, func(args []string) (Request, error) {
		uris, err := catalogURIs(args, MaxQueueRemovals, "track", "episode")
		if err != nil {
			return Request{}, err
		}
		q := url.Values{"uris": {strings.Join(uris, ",")}}
		return Request{Method: http.MethodDelete, Path: "/me/player/queue", Query: q, View: "mutation"}, nil
	})
	cmd.Long = "Remove every upcoming occurrence of up to 50 tracks or episodes from the active " +
		"device's queue, including tracks coming up from the album or playlist that is playing. " +
		"Needs the cookie sign-in (or --transport connect): the Web API can't remove queue items."
	return cmd
}

// PlayerRequest builds the request that 'spotplay NAME ARGS...' sends to the
// active device, with the same validation. "queue" lists the queue and "add"
// appends to it. Interactive front ends use it instead of rebuilding requests.
func PlayerRequest(name string, args ...string) (Request, error) {
	op, ok := findPlayerOperation(name)
	if !ok {
		return Request{}, fmt.Errorf("unknown player command %q", name)
	}
	if lowest, highest := playerArity(op); len(args) < lowest || len(args) > highest {
		return Request{}, fmt.Errorf("%s: wrong number of arguments", name)
	}
	return buildPlayerRequest(op, name, "", args)
}

func findPlayerOperation(name string) (playerOperation, bool) {
	switch name {
	case "queue":
		return queueList, true
	case "add":
		return queueAdd, true
	}
	for _, op := range playerOperations {
		if opName, _, _ := strings.Cut(op.use, " "); opName == name {
			return op, true
		}
	}
	return playerOperation{}, false
}

// playerArity returns how many positional arguments an operation takes.
func playerArity(op playerOperation) (lowest, highest int) {
	switch _, operand, _ := strings.Cut(op.use, " "); operand {
	case "":
		return 0, 0
	case "[URI]":
		return 0, 1
	default:
		return 1, 1
	}
}

func newPlayerCommand(op playerOperation, run requestRunner) *cobra.Command {
	name, _, _ := strings.Cut(op.use, " ")
	arity := cobra.NoArgs
	switch lowest, highest := playerArity(op); {
	case highest == 0:
	case lowest == 0:
		arity = cobra.MaximumNArgs(highest)
	default:
		arity = cobra.ExactArgs(highest)
	}
	var device, context string
	cmd := requestCommand(op.use, op.short, arity, run, func(args []string) (Request, error) {
		r, err := buildPlayerRequest(op, name, device, args)
		if err != nil || context == "" {
			return r, err
		}
		return withPlayContext(r, context)
	})
	if name == "play" || name == "add" {
		cmd.Long = op.short + ". URI accepts a Spotify URI, open.spotify.com URL, or bare track ID."
	}
	if name == "play" {
		cmd.Long += " With --context, URI is the track or episode to start from in that album, " +
			"playlist or artist, and playback continues with the rest of it."
		cmd.Flags().StringVar(&context, "context", "", "album, playlist or artist to play URI in")
	}
	if op.device {
		// Only operations with a device_id query parameter accept --device.
		cmd.Flags().Func("device", "Connect device ID (default: the active device)", func(id string) error {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("empty device ID")
			}
			device = id
			return nil
		})
	}
	return cmd
}

// withPlayContext turns 'play TRACK' into playing CONTEXT from TRACK.
func withPlayContext(r Request, context string) (Request, error) {
	uris := BodyURIs(r.Body, "uris")
	if len(uris) != 1 {
		return Request{}, fmt.Errorf("--context needs the track or episode to start from")
	}
	uri, err := SpotifyURI(context, "", "album", "playlist", "artist")
	if err != nil {
		return Request{}, fmt.Errorf("--context: %w", err)
	}
	r.Body = map[string]any{"context_uri": uri, "offset": map[string]any{"uri": uris[0]}}
	return r, nil
}

func buildPlayerRequest(op playerOperation, name, device string, args []string) (Request, error) {
	r := Request{Method: op.method, Path: op.path, View: op.view}
	query := url.Values{}
	if device != "" {
		query.Set("device_id", device)
	}
	arg := ""
	if len(args) != 0 {
		arg = args[0]
	}
	switch name {
	case "transfer":
		if strings.TrimSpace(arg) == "" {
			return Request{}, fmt.Errorf("expected a nonempty Connect device ID")
		}
		r.Body = map[string]any{"device_ids": []string{arg}}
	case "play":
		if len(args) == 0 { // Resume without a JSON body.
			break
		}
		uri, err := SpotifyURI(arg, "track", "track", "episode", "album", "artist", "playlist")
		if err != nil {
			return Request{}, err
		}
		if strings.HasPrefix(uri, "spotify:track:") || strings.HasPrefix(uri, "spotify:episode:") {
			r.Body = map[string]any{"uris": []string{uri}}
		} else {
			r.Body = map[string]any{"context_uri": uri}
		}
	case "volume":
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n < 0 || n > 100 {
			return Request{}, fmt.Errorf("PERCENT must be an integer from 0 to 100")
		}
		query.Set("volume_percent", strconv.FormatInt(n, 10))
	case "seek":
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n < 0 {
			return Request{}, fmt.Errorf("POSITION_MS must be a nonnegative integer")
		}
		query.Set("position_ms", strconv.FormatInt(n, 10))
	case "repeat":
		switch arg {
		case "off", "track", "context":
			query.Set("state", arg)
		default:
			return Request{}, fmt.Errorf("MODE must be off, track, or context")
		}
	case "shuffle":
		switch arg {
		case "on", "true":
			query.Set("state", "true")
		case "off", "false":
			query.Set("state", "false")
		default:
			return Request{}, fmt.Errorf("STATE must be on or off (or true or false)")
		}
	case "add":
		uri, err := SpotifyURI(arg, "track", "track", "episode")
		if err != nil {
			return Request{}, err
		}
		query.Set("uri", uri)
	}
	if len(query) != 0 {
		r.Query = query
	}
	return r, nil
}
