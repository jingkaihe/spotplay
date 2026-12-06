package spotify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"spotplay/internal/commands"
)

func connectPlayer(ctx context.Context, auth connectAuth, r commands.Request) ([]byte, error) {
	return runConnectPlayer(ctx, auth, r, readConnect, openConnect)
}

type playerOpen func(context.Context, connectAuth) (*connectController, error)

func runConnectPlayer(ctx context.Context, auth connectAuth, r commands.Request, read, open playerOpen) ([]byte, error) {
	if r.Method == "GET" {
		open = read // Cluster-only reads need no registered controller.
	}
	c, err := open(ctx, auth)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return playerSnapshot(c.State, c.DeviceID).handle(ctx, r, c.Send)
}

// Only unreserved URL-segment characters are allowed. Never clean, trim or
// escape an untrusted ID into another (possibly valid) device's route.
var playerDeviceID = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,256}$`)

func validPlayerDeviceID(id string) bool {
	return id != "." && id != ".." && playerDeviceID.MatchString(id)
}

type playerCluster struct {
	source, active string
	devices        map[string]objectMap
	player         objectMap
	serverTime     int64 // Unix milliseconds when Spotify sent the snapshot.
}

func playerSnapshot(raw objectMap, source string) playerCluster {
	serverTime, _ := playerNumber(raw["server_timestamp_ms"])
	if nested := object(raw["cluster"]); nested != nil {
		raw = nested
	}
	if t, ok := playerNumber(raw["server_timestamp_ms"]); ok {
		serverTime = t
	}
	s := playerCluster{
		source:     source,
		devices:    make(map[string]objectMap),
		player:     object(raw["player_state"]),
		serverTime: serverTime,
	}
	devices := object(raw["devices"])
	if devices == nil {
		devices = object(raw["device"])
	}
	var flagged []string
	for id, value := range devices {
		d := object(value)
		if info := object(d["device_info"]); info != nil {
			d = info
		}
		// Observer registrations use hobs_<device id>. A read-only cluster
		// fetch has no local ID, so also check the registration and capabilities.
		if d == nil || !validPlayerDeviceID(id) || id == source || strings.HasPrefix(id, "hobs_") {
			continue
		}
		if d["hidden"] == true || object(d["capabilities"])["hidden"] == true {
			continue
		}
		s.devices[id] = d
		if d["is_active"] == true || d["is_active_device"] == true || d["is_currently_playing"] == true {
			flagged = append(flagged, id)
		}
	}
	active, supplied := raw["active_device_id"]
	s.active, _ = active.(string)
	// Flags can fill in a missing ID, but must not override a malformed one.
	if len(flagged) == 1 && (!supplied || active == "") {
		s.active = flagged[0]
	}
	return s
}

type playerSend func(context.Context, string, string, any) error

func (s playerCluster) handle(ctx context.Context, r commands.Request, send playerSend) ([]byte, error) {
	switch r.Method + " " + r.Path {
	case "GET /me/player/devices":
		list := make([]objectMap, 0, len(s.devices))
		for _, id := range slices.Sorted(maps.Keys(s.devices)) {
			list = append(list, s.deviceView(id))
		}
		return json.Marshal(objectMap{"devices": list})
	case "GET /me/player":
		return json.Marshal(s.statusView())
	case "GET /me/player/queue":
		queue := []objectMap{}
		for _, entry := range array(s.player["next_tracks"]) {
			if item := playerItem(entry); item != nil {
				queue = append(queue, item)
			}
		}
		return json.Marshal(objectMap{"currently_playing": s.currentItem(), "queue": queue})
	default:
		return nil, s.command(ctx, r, send)
	}
}

func playerCommandID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// Player requests are built locally. Refuse malformed or multi-target bodies
// rather than turning a bad transfer into an active-device command.
func singlePlayerValue(value any) string {
	switch ids := value.(type) {
	case []string:
		if len(ids) == 1 {
			return ids[0]
		}
	case []any:
		if len(ids) == 1 {
			id, _ := ids[0].(string)
			return id
		}
	}
	return ""
}

func (s playerCluster) targetDevice(r commands.Request) (string, error) {
	target := s.active
	switch {
	case r.Method == "PUT" && r.Path == "/me/player":
		target = singlePlayerValue(object(r.Body)["device_ids"])
	case r.Query.Has("device_id"):
		target = singlePlayerValue(r.Query["device_id"])
	case target == "":
		return "", errors.New("no active Connect device; choose an ID from 'spotplay devices'")
	}
	if !validPlayerDeviceID(target) {
		return "", errors.New("missing or invalid Connect target ID")
	}
	d := s.devices[target]
	if d == nil || d["is_restricted"] == true || d["is_offline"] == true {
		return "", errors.New("Connect target unavailable; check 'spotplay devices'")
	}
	return target, nil
}

func (s playerCluster) command(ctx context.Context, r commands.Request, send playerSend) error {
	if !validPlayerDeviceID(s.source) || strings.HasPrefix(s.source, "hobs_") {
		return errors.New("missing or invalid local Connect controller ID")
	}
	target, err := s.targetDevice(r)
	if err != nil {
		return err
	}
	route := "/from/" + s.source + "/to/" + target
	// Send once. A retry after an uncertain outcome could skip two tracks
	// or append the same track twice.
	switch r.Method + " " + r.Path {
	case "PUT /me/player":
		payload := objectMap{
			"transfer_options": objectMap{"restore_paused": "restore"},
			"command_id":       playerCommandID(),
		}
		return send(ctx, "POST", "/connect/transfer"+route, payload)
	case "PUT /me/player/volume":
		pct, err := strconv.Atoi(r.Query.Get("volume_percent"))
		if err != nil || pct < 0 || pct > 100 {
			return errors.New("invalid Connect volume percentage")
		}
		volume := (pct*65535 + 50) / 100
		return send(ctx, "PUT", "/connect/volume"+route, objectMap{"volume": volume})
	default:
		var command objectMap
		if r.Method+" "+r.Path == "DELETE /me/player/queue" {
			command, err = s.removeFromQueue(r)
		} else {
			command, err = playerCommandBody(r)
		}
		if err != nil {
			return err
		}
		command["logging_params"] = objectMap{"command_id": playerCommandID()}
		return send(ctx, "POST", "/player/command"+route, objectMap{"command": command})
	}
}

// removeFromQueue edits the queue the way the web player does: it sends back
// the upcoming entries it was given, as given, minus the removed ones. The
// revision lets Spotify refuse an edit of a queue that has since changed.
func (s playerCluster) removeFromQueue(r commands.Request) (objectMap, error) {
	if reasons := array(object(s.player["restrictions"])["disallow_set_queue_reasons"]); len(reasons) > 0 {
		return nil, fmt.Errorf("the playing device doesn't allow editing its queue (%s)", text(reasons[0]))
	}
	revision, _ := s.player["queue_revision"].(string)
	if revision == "" {
		return nil, errors.New("Connect snapshot has no queue revision; nothing was removed")
	}
	remove := map[string]bool{}
	for _, raw := range strings.Split(r.Query.Get("uris"), ",") {
		uri, err := commands.SpotifyURI(raw, "", "track", "episode")
		if err != nil {
			return nil, fmt.Errorf("Connect queue remove: %w", err)
		}
		remove[uri] = true
	}
	next := array(s.player["next_tracks"])
	kept := make([]any, 0, len(next))
	for _, entry := range next {
		if !remove[playerString(object(entry)["uri"])] {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(next) {
		return nil, errors.New("not in the upcoming queue; check 'spotplay queue'")
	}
	previous := array(s.player["prev_tracks"])
	if previous == nil {
		previous = []any{}
	}
	return objectMap{
		"endpoint":       "set_queue",
		"next_tracks":    kept,
		"prev_tracks":    previous,
		"queue_revision": revision,
	}, nil
}

func playerCommandBody(r commands.Request) (objectMap, error) {
	switch r.Method + " " + r.Path {
	case "PUT /me/player/play":
		return playerPlayBody(r.Body)
	case "PUT /me/player/pause":
		return objectMap{"endpoint": "pause"}, nil
	case "POST /me/player/next":
		return objectMap{"endpoint": "skip_next"}, nil
	case "POST /me/player/previous":
		return objectMap{"endpoint": "skip_prev"}, nil
	case "PUT /me/player/seek":
		ms, err := strconv.ParseInt(r.Query.Get("position_ms"), 10, 64)
		if err != nil || ms < 0 {
			return nil, errors.New("invalid Connect seek position")
		}
		return objectMap{"endpoint": "seek_to", "value": ms}, nil
	case "PUT /me/player/shuffle":
		v := r.Query.Get("state")
		if v != "true" && v != "false" {
			return nil, errors.New("invalid Connect shuffle state")
		}
		return objectMap{"endpoint": "set_shuffling_context", "value": v == "true"}, nil
	case "PUT /me/player/repeat":
		mode := r.Query.Get("state")
		if mode != "off" && mode != "track" && mode != "context" {
			return nil, errors.New("invalid Connect repeat mode")
		}
		return objectMap{
			"endpoint":          "set_options",
			"repeating_track":   mode == "track",
			"repeating_context": mode == "context",
		}, nil
	case "POST /me/player/queue":
		uri, err := commands.SpotifyURI(r.Query.Get("uri"), "", "track", "episode")
		if err != nil {
			return nil, fmt.Errorf("Connect queue add: %w", err)
		}
		return objectMap{"endpoint": "add_to_queue", "track": objectMap{"uri": uri}}, nil
	default:
		return nil, fmt.Errorf("unsupported Connect request: %s %s", r.Method, r.Path)
	}
}

func playerPlayBody(raw any) (objectMap, error) {
	if raw == nil {
		return objectMap{"endpoint": "resume"}, nil
	}
	body := object(raw)
	contextURI, hasContext := body["context_uri"]
	items, hasItems := body["uris"]
	offset, hasOffset := body["offset"]
	var uri, start string
	var err error
	switch {
	case hasContext && hasItems:
		return nil, errors.New("Connect play cannot combine context_uri and uris")
	case hasOffset && !hasContext:
		return nil, errors.New("Connect play offset needs a context_uri")
	case hasContext:
		uri, err = commands.SpotifyURI(playerString(contextURI), "", "album", "artist", "playlist")
		if err == nil && hasOffset {
			start, err = commands.SpotifyURI(playerString(object(offset)["uri"]), "", "track", "episode")
		}
	case hasItems:
		uri, err = commands.SpotifyURI(singlePlayerValue(items), "", "track", "episode")
		start = uri
	default:
		return nil, errors.New("Connect play requires context_uri or uris")
	}
	if err != nil {
		return nil, fmt.Errorf("Connect play: %w", err)
	}
	command := objectMap{
		"endpoint": "play",
		"context":  objectMap{"uri": uri, "url": "context://" + uri},
	}
	if start != "" {
		command["options"] = objectMap{"skip_to": objectMap{"track_uri": start}}
	}
	return command, nil
}

func playerString(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// The Connect snapshot encodes some protobuf integers (and track metadata)
// as decimal strings. Keep unknown distinct from zero, e.g. a muted device.
func playerNumber(values ...any) (int64, bool) {
	for _, v := range values {
		switch n := v.(type) {
		case float64:
			if n >= 0 && float64(int64(n)) == n {
				return int64(n), true
			}
		case int:
			if n >= 0 {
				return int64(n), true
			}
		case int64:
			if n >= 0 {
				return n, true
			}
		case string, json.Number:
			if i, err := strconv.ParseInt(fmt.Sprint(n), 10, 64); err == nil && i >= 0 {
				return i, true
			}
		}
	}
	return 0, false
}

func (s playerCluster) deviceView(id string) objectMap {
	d := s.devices[id]
	view := objectMap{
		"id":            id,
		"name":          playerString(d["name"], d["device_name"]),
		"type":          playerString(d["device_type"]),
		"is_active":     id == s.active,
		"is_restricted": d["is_restricted"] == true,
	}
	if vol, ok := playerNumber(d["volume"]); ok && vol <= 65535 {
		view["volume_percent"] = (vol*100 + 32767) / 65535
	} else if pct, ok := playerNumber(d["volume_percent"]); ok && pct <= 100 {
		view["volume_percent"] = pct
	}
	return view
}

func playerItem(entry any) objectMap {
	d := object(entry)
	if nested := object(d["track"]); nested != nil {
		d = nested
	}
	uri := playerString(d["uri"])
	parts := strings.SplitN(uri, ":", 3)
	if len(parts) != 3 || parts[0] != "spotify" || parts[2] == "" {
		return nil // Not a media item (e.g. a queue delimiter).
	}
	m := object(d["metadata"])
	item := objectMap{
		"uri":  uri,
		"type": parts[1],
		"name": playerString(m["title"], d["name"]),
	}
	if n, ok := playerNumber(m["duration"], d["duration_ms"]); ok {
		item["duration_ms"] = n
	}
	if artists := playerArtists(m, d); len(artists) > 0 {
		item["artists"] = artists
	}
	if name := playerString(m["show_name"], object(d["show"])["name"]); name != "" {
		item["show"] = objectMap{"name": name}
	}
	return item
}

func playerArtists(metadata, track objectMap) []objectMap {
	names := map[int]string{}
	for k, v := range metadata {
		suffix, numbered := strings.CutPrefix(k, "artist_name:")
		switch {
		case k == "artist_name":
			names[0] = playerString(v)
		case numbered:
			if i, err := strconv.Atoi(suffix); err == nil && i > 0 && strconv.Itoa(i) == suffix {
				names[i] = playerString(v)
			}
		}
	}
	var artists []objectMap
	for _, k := range slices.Sorted(maps.Keys(names)) {
		if names[k] != "" {
			artists = append(artists, objectMap{"name": names[k]})
		}
	}
	if len(artists) > 0 {
		return artists
	}
	for _, a := range array(track["artists"]) {
		if name := playerString(object(a)["name"]); name != "" {
			artists = append(artists, objectMap{"name": name})
		}
	}
	return artists
}

func (s playerCluster) currentItem() objectMap {
	for _, key := range []string{"track", "current_track", "item"} {
		if item := playerItem(s.player[key]); item != nil {
			if n, ok := playerNumber(s.player["duration"]); ok && item["duration_ms"] == nil {
				item["duration_ms"] = n
			}
			return item
		}
	}
	return nil
}

func playerIsPlaying(p objectMap) bool {
	// Connect may report is_playing even while paused. Other snapshots
	// have only is_paused; do not mistake an absent flag for false.
	if p["is_paused"] == true {
		return false
	}
	if playing, ok := p["is_playing"].(bool); ok {
		return playing
	}
	return p["is_paused"] == false
}

func (s playerCluster) statusView() objectMap {
	p := s.player
	if len(p) == 0 || s.devices[s.active] == nil {
		return nil
	}
	opts := object(p["options"])
	repeat := playerString(p["repeat_mode"], p["repeat"], "off")
	if opts != nil {
		switch {
		case opts["repeating_track"] == true:
			repeat = "track"
		case opts["repeating_context"] == true:
			repeat = "context"
		default:
			repeat = "off"
		}
	}
	shuffle, ok := opts["shuffling_context"].(bool)
	if !ok {
		shuffle = p["shuffle"] == true
	}
	playing := playerIsPlaying(p)
	item := s.currentItem()
	position, _ := playerNumber(p["position_as_of_timestamp"], p["position_ms"], p["position"])
	if playing {
		position += s.playedSince(p)
	}
	if duration, ok := item["duration_ms"].(int64); ok && position > duration {
		position = duration
	}
	return objectMap{
		"device":        s.deviceView(s.active),
		"item":          item,
		"progress_ms":   position,
		"is_playing":    playing,
		"shuffle_state": shuffle,
		"repeat_state":  repeat,
	}
}

// playedSince returns how far playback has advanced between the player's
// last report (position_as_of_timestamp at timestamp) and the snapshot.
func (s playerCluster) playedSince(p objectMap) int64 {
	at, ok := playerNumber(p["timestamp"])
	if !ok || s.serverTime <= at {
		return 0
	}
	speed, ok := p["playback_speed"].(float64)
	if !ok || speed <= 0 {
		speed = 1
	}
	return int64(float64(s.serverTime-at) * speed)
}
