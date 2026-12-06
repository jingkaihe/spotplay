package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// pfDecorateBatch bounds one decorateContextTracks request. The web player
// decorates whole queues at once; 50 keeps each response modest.
const pfDecorateBatch = 50

// decorateTracks looks up track metadata (no play counts) for many URIs in as
// few requests as possible. Unknown tracks are left out of the result.
func (c *pfClient) decorateTracks(ctx context.Context, uris []string) (map[string]objectMap, error) {
	found := make(map[string]objectMap, len(uris))
	for start := 0; start < len(uris); start += pfDecorateBatch {
		batch := uris[start:min(start+pfDecorateBatch, len(uris))]
		data, err := c.query(ctx, "decorateContextTracks", objectMap{"uris": batch}, pfDecorateTracks)
		if err != nil {
			return nil, err
		}
		var raw objectMap
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, errors.New("Spotify catalog returned an invalid response")
		}
		for _, v := range array(object(raw["data"])["tracks"]) {
			d := object(v)
			if text(d["__typename"]) != "Track" {
				continue // NotFound placeholders keep the positions of unknown URIs.
			}
			if item := pfTrackItem(d); item != nil {
				found[text(item["uri"])] = item
			}
		}
	}
	return found, nil
}

// decoratePlayerTracks fills in what Connect snapshots usually omit. The
// cluster names only the URIs of the current and queued tracks; the device
// that is playing decides whether titles and artists come along, and phones
// rarely send them. The snapshot is the answer to the read, so a failed lookup
// only costs the details: the command still prints the snapshot, with a notice.
func decoratePlayerTracks(ctx context.Context, c *pfClient, data []byte, notices io.Writer) ([]byte, error) {
	var view objectMap
	if json.Unmarshal(data, &view) != nil || view == nil {
		return data, nil // Nothing is playing.
	}
	var items []objectMap
	for _, key := range []string{"item", "currently_playing"} {
		if item := object(view[key]); item != nil {
			items = append(items, item)
		}
	}
	for _, v := range array(view["queue"]) {
		if item := object(v); item != nil {
			items = append(items, item)
		}
	}
	var uris []string
	seen := map[string]bool{}
	for _, item := range items {
		uri := text(item["uri"])
		if item["type"] == "track" && !seen[uri] {
			seen[uri] = true
			uris = append(uris, uri)
		}
	}
	if len(uris) == 0 {
		return data, nil
	}
	found, err := c.decorateTracks(ctx, uris)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var limit *rateLimitError
		if errors.As(err, &limit) {
			_ = saveCooldown(limit.until, time.Now())
		}
		fmt.Fprintf(notices, "spotplay: showing playback without track details: %v\n", err)
		return data, nil
	}
	for _, item := range items {
		if details := found[text(item["uri"])]; details != nil {
			mergeMissing(item, details)
		}
	}
	return json.Marshal(view)
}

// mergeMissing copies fields that dst lacks or has left empty.
func mergeMissing(dst, src objectMap) {
	for key, value := range src {
		if current, ok := dst[key]; !ok || current == "" || current == nil {
			dst[key] = value
		}
	}
}
