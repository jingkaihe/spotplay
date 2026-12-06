package spotify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"spotplay/internal/commands"
)

type objectMap = map[string]any

func object(v any) objectMap { x, _ := v.(map[string]any); return x }
func array(v any) []any      { x, _ := v.([]any); return x }
func text(v any) string      { s, _ := v.(string); return oneLine(s) }

func itemRow(v any) string {
	name, by, uri := itemFields(v)
	return strings.Join([]string{name, by, uri}, "\t")
}

// trackRow adds the album, length and play count (when known) to a track.
// Unknown tracks keep their row, labelled with the URI that was requested.
func trackRow(v any, requested string) string {
	m := object(v)
	if m == nil {
		return strings.Join([]string{"(unavailable)", "", "", "", "", requested}, "\t")
	}
	name, by, uri := itemFields(m)
	length := ""
	if _, ok := m["duration_ms"].(float64); ok {
		length = clock(m["duration_ms"])
	}
	plays := ""
	if n, ok := m["playcount"].(float64); ok {
		plays = groupDigits(int64(n)) + " plays"
	}
	album := text(object(m["album"])["name"])
	return strings.Join([]string{name, by, album, length, plays, uri}, "\t")
}

func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func itemFields(v any) (name, by, uri string) {
	m := object(v)
	if m["name"] == nil && m["uri"] == nil {
		for _, k := range []string{"item", "track", "album", "episode", "show", "audiobook"} {
			if x := object(m[k]); x != nil {
				m = x
				break
			}
		}
	}
	name = strings.TrimSpace(text(m["name"]))
	if name == "" {
		name = "(unavailable)"
	}
	var names []string
	for _, k := range []string{"artists", "authors"} {
		for _, a := range array(m[k]) {
			if n := text(object(a)["name"]); n != "" {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		for _, s := range []string{text(object(m["owner"])["display_name"]), text(object(m["show"])["name"]), text(m["publisher"])} {
			if s != "" {
				names = append(names, s)
				break
			}
		}
	}
	return name, strings.Join(names, ", "), text(m["uri"])
}
func clock(v any) string {
	ms, _ := v.(float64)
	s := int(ms / 1000)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// Render writes the response as indented JSON or the command's terminal view.
func Render(w io.Writer, r commands.Request, data []byte, jsonMode bool) error {
	if jsonMode {
		if len(data) == 0 {
			_, err := fmt.Fprintln(w, "null")
			return err
		}
		var b bytes.Buffer
		if err := json.Indent(&b, data, "", "  "); err != nil {
			return err
		}
		_, err := fmt.Fprintln(w, b.String())
		return err
	}
	var value any
	if len(data) != 0 {
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
	}
	m := object(value)
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	switch {
	case r.View == "mutation":
		fmt.Fprintln(t, "OK")
	case r.View == "contains":
		ids := strings.Split(r.Query.Get("uris"), ",")
		results := array(value)
		if len(results) != len(ids) {
			return fmt.Errorf("unexpected library membership response")
		}
		for i, v := range results {
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("unexpected library membership value")
			}
			fmt.Fprintf(t, "%t\t%s\n", b, ids[i])
		}
	case r.View == "object":
		fmt.Fprintln(t, itemRow(m))
	case r.View == "page" || strings.HasPrefix(r.View, "search:"):
		if key, ok := strings.CutPrefix(r.View, "search:"); ok {
			m = object(m[key])
		}
		items, ok := m["items"].([]any)
		if !ok {
			return fmt.Errorf("unexpected Spotify response for %s: expected a page with an items array", r.Path)
		}
		if len(items) == 0 {
			if strings.HasPrefix(r.Path, "/me/") && r.Path != "/me/playlists" {
				fmt.Fprintf(t, "No saved %s on this page.\n", strings.TrimPrefix(r.Path, "/me/"))
			} else {
				fmt.Fprintln(t, "No results.")
			}
		} else {
			for _, v := range items {
				fmt.Fprintln(t, itemRow(v))
			}
		}
		if m["next"] != nil {
			offset, _ := strconv.Atoi(r.Query.Get("offset"))
			if len(items) > 0 {
				fmt.Fprintf(t, "Next page: --offset %d\n", offset+len(items))
			}
		}
	case r.View == "tracks":
		if artist := object(m["artist"]); artist != nil {
			// No tab: the header must not widen the rank column.
			header := text(artist["name"])
			if n, ok := artist["monthly_listeners"].(float64); ok {
				header += " (" + groupDigits(int64(n)) + " monthly listeners)"
			}
			fmt.Fprintln(t, header)
		}
		tracks := array(m["tracks"])
		if len(tracks) == 0 {
			fmt.Fprintln(t, "No tracks.")
		}
		var requested []string
		if ids := r.Query.Get("ids"); ids != "" {
			requested = strings.Split(ids, ",")
		}
		for n, v := range tracks {
			uri := ""
			if n < len(requested) {
				uri = "spotify:track:" + requested[n]
			}
			fmt.Fprintf(t, "%d\t%s\n", n+1, trackRow(v, uri))
		}
	case r.View == "devices":
		devices := array(m["devices"])
		if len(devices) == 0 {
			fmt.Fprintln(t, "No Connect devices. Open Spotify on a device, then try again.")
		} else {
			fmt.Fprintln(t, "DEVICE ID\tNAME\tTYPE\tSTATE")
			for _, v := range devices {
				d := object(v)
				state := ""
				if d["is_active"] == true {
					state = "active"
				}
				if d["is_restricted"] == true {
					state = strings.TrimSpace(state + " restricted")
				}
				fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", text(d["id"]), text(d["name"]), text(d["type"]), state)
			}
		}
	case r.View == "status":
		if m == nil {
			fmt.Fprintln(t, "No active playback.")
			break
		}
		state := "Paused"
		if m["is_playing"] == true {
			state = "Playing"
		}
		fmt.Fprintf(t, "%s on %s\n", state, text(object(m["device"])["name"]))
		if i := object(m["item"]); i != nil {
			fmt.Fprintln(t, itemRow(i))
			fmt.Fprintf(t, "%s / %s\n", clock(m["progress_ms"]), clock(i["duration_ms"]))
		}
	case r.View == "queue":
		if i := m["currently_playing"]; i != nil {
			fmt.Fprintln(t, "Now\t"+itemRow(i))
		}
		items := array(m["queue"])
		if len(items) == 0 {
			fmt.Fprintln(t, "Queue is empty.")
		}
		for n, i := range items {
			fmt.Fprintf(t, "%d\t%s\n", n+1, itemRow(i))
		}
	default:
		return fmt.Errorf("unknown output view %q", r.View)
	}
	return t.Flush()
}
