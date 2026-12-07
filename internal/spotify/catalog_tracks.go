package spotify

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"time"

	"spotplay/internal/commands"
)

// lookupConcurrency bounds parallel single-item lookups. Spotify rate-limits
// bursts, and 'track info' accepts at most 50 tracks.
const lookupConcurrency = 4

// lookupTracks answers a 'track info' request with one lookup per distinct
// track, in input order. A nil item marks an unknown track. The first error
// cancels the remaining lookups.
func lookupTracks(
	ctx context.Context, r commands.Request,
	lookup func(context.Context, string) (objectMap, error),
) ([]byte, error) {
	ids := strings.Split(r.Query.Get("ids"), ",")
	if len(ids) == 0 || len(ids) > commands.MaxTrackLookups {
		return nil, fmt.Errorf("expected 1 to %d track IDs", commands.MaxTrackLookups)
	}
	var distinct []string
	slot := make(map[string]int, len(ids))
	for _, id := range ids {
		// Requests are built locally; still never put an unchecked ID in a path.
		if _, err := commands.SpotifyURI(id, "track", "track"); err != nil {
			return nil, fmt.Errorf("track lookup: %w", err)
		}
		if _, seen := slot[id]; !seen {
			slot[id] = len(distinct)
			distinct = append(distinct, id)
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	found := make([]objectMap, len(distinct)) // Each goroutine writes only its own index.
	var wg sync.WaitGroup
	slots := make(chan struct{}, lookupConcurrency)
	for i, id := range distinct {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
			item, err := lookup(ctx, id)
			if err != nil {
				cancel(err)
				return
			}
			found[i] = item
		}()
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	tracks := make([]objectMap, len(ids))
	for i, id := range ids {
		tracks[i] = found[slot[id]]
	}
	return json.Marshal(objectMap{"tracks": tracks})
}

// artistTopTracksID returns the validated artist ID of a top-tracks path.
func artistTopTracksID(path string) string {
	id, hasPrefix := strings.CutPrefix(path, "/artists/")
	id, hasSuffix := strings.CutSuffix(id, "/top-tracks")
	if !hasPrefix || !hasSuffix {
		return ""
	}
	if _, err := commands.SpotifyURI(id, "artist", "artist"); err != nil {
		return ""
	}
	return id
}

// artistTopTracks reads the artist page's Popular list: ten tracks with play
// counts, plus the artist's audience figures.
func (c *pfClient) artistTopTracks(ctx context.Context, id string) ([]byte, error) {
	union, err := c.artistOverview(ctx, id)
	if err != nil {
		return nil, err
	}
	tracks := []objectMap{}
	var uris []string
	for _, v := range array(object(object(union["discography"])["topTracks"])["items"]) {
		if item := pfTrackItem(object(object(v)["track"])); item != nil {
			tracks = append(tracks, item)
			uris = append(uris, text(item["uri"]))
		}
	}
	// The Popular list omits album names. They are a convenience: keep the
	// list if the lookup fails, unless Spotify asked us to back off.
	if len(uris) > 0 {
		details, err := c.decorateTracks(ctx, uris)
		var limit *rateLimitError
		if errors.As(err, &limit) || ctx.Err() != nil {
			return nil, cmp.Or(ctx.Err(), err)
		}
		for _, item := range tracks {
			if album, ok := item["album"].(objectMap); ok {
				if found, ok := details[text(item["uri"])]["album"].(objectMap); ok {
					mergeMissing(album, found)
				}
			}
		}
	}
	artist := pfEntityRef(text(union["uri"]))
	artist["name"] = text(object(union["profile"])["name"])
	stats := object(union["stats"])
	for key, field := range map[string]string{"followers": "followers", "monthlyListeners": "monthly_listeners"} {
		if n, ok := playerNumber(stats[key]); ok {
			artist[field] = n
		}
	}
	if images := pfImages(union); images != nil {
		artist["images"] = images
	}
	return json.Marshal(objectMap{"artist": artist, "tracks": tracks})
}

// artistOverview returns what the artist page shows: profile, stats, Popular
// tracks and discography.
func (c *pfClient) artistOverview(ctx context.Context, id string) (objectMap, error) {
	vars := objectMap{"uri": "spotify:artist:" + id, "locale": "", "includePrerelease": true}
	data, err := c.query(ctx, "queryArtistOverview", vars, pfArtistOverview)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	union := object(object(raw["data"])["artistUnion"])
	if text(union["__typename"]) != "Artist" {
		return nil, errors.New("artist not found")
	}
	return union, nil
}

// track looks up one track with its play count.
func (c *pfClient) track(ctx context.Context, id string) (objectMap, error) {
	data, err := c.query(ctx, "getTrack", objectMap{"uri": "spotify:track:" + id}, pfGetTrack)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	union := object(object(raw["data"])["trackUnion"])
	if union == nil {
		return nil, errors.New("Spotify catalog returned no track data")
	}
	if text(union["__typename"]) != "Track" {
		return nil, nil // NotFound and other unavailable content.
	}
	return pfTrackItem(union), nil
}

// pfDecorateBatch bounds one decorate request. The web player decorates
// whole queues at once; 50 keeps each response modest.
const pfDecorateBatch = 50

// trackCache keeps decorated tracks and episodes for the life of the process,
// so a session that keeps reading the same playback, like the TUI, looks each
// one up once. Callers only read the cached maps.
type trackCache struct {
	mu     sync.Mutex
	tracks map[string]objectMap
}

// trackCacheLimit bounds the cache; it starts over when full.
const trackCacheLimit = 1024

// playerTracks serves the player reads of this process.
var playerTracks = &trackCache{}

// lookup returns the cached tracks and the URIs still to look up.
func (c *trackCache) lookup(uris []string) (map[string]objectMap, []string) {
	found := make(map[string]objectMap, len(uris))
	if c == nil {
		return found, uris
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var missing []string
	for _, uri := range uris {
		if track, ok := c.tracks[uri]; ok {
			found[uri] = track
		} else {
			missing = append(missing, uri)
		}
	}
	return found, missing
}

func (c *trackCache) store(tracks map[string]objectMap) {
	if c == nil || len(tracks) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tracks == nil || len(c.tracks)+len(tracks) > trackCacheLimit {
		c.tracks = make(map[string]objectMap, len(tracks))
	}
	maps.Copy(c.tracks, tracks)
}

// decorateTracks looks up track metadata (no play counts) for many URIs in as
// few requests as possible. Unknown tracks are left out of the result.
func (c *pfClient) decorateTracks(ctx context.Context, uris []string) (map[string]objectMap, error) {
	return c.decorate(ctx, uris, "decorateContextTracks", "tracks", "Track")
}

// decorateEpisodes is decorateTracks for podcast episodes, which the web
// player decorates with the same persisted query under another name.
func (c *pfClient) decorateEpisodes(ctx context.Context, uris []string) (map[string]objectMap, error) {
	return c.decorate(ctx, uris, "decorateContextEpisodesOrChapters", "episodes", "Episode")
}

func (c *pfClient) decorate(ctx context.Context, uris []string, op, field, typename string) (map[string]objectMap, error) {
	found, uris := c.tracks.lookup(uris)
	fresh := make(map[string]objectMap, len(uris))
	defer func() { c.tracks.store(fresh) }()
	for start := 0; start < len(uris); start += pfDecorateBatch {
		batch := uris[start:min(start+pfDecorateBatch, len(uris))]
		data, err := c.query(ctx, op, objectMap{"uris": batch}, pfDecorateTracks)
		if err != nil {
			return nil, err
		}
		var raw objectMap
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, errors.New("Spotify catalog returned an invalid response")
		}
		for _, v := range array(object(raw["data"])[field]) {
			d := object(v)
			if text(d["__typename"]) != typename {
				continue // NotFound placeholders keep the positions of unknown URIs.
			}
			if item := pfTrackItem(d); item != nil {
				found[text(item["uri"])] = item
				fresh[text(item["uri"])] = item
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
	// Tracks and episodes are looked up separately, once each.
	uris := map[string][]string{}
	seen := map[string]bool{}
	for _, item := range items {
		uri, kind := text(item["uri"]), text(item["type"])
		if (kind == "track" || kind == "episode") && !seen[uri] {
			seen[uri] = true
			uris[kind] = append(uris[kind], uri)
		}
	}
	found := map[string]objectMap{}
	var err error
	for _, lookup := range []struct {
		kind     string
		decorate func(context.Context, []string) (map[string]objectMap, error)
	}{{"track", c.decorateTracks}, {"episode", c.decorateEpisodes}} {
		if len(uris[lookup.kind]) == 0 {
			continue
		}
		var details map[string]objectMap
		if details, err = lookup.decorate(ctx, uris[lookup.kind]); err != nil {
			break // Don't send another request after a failure, e.g. a 429.
		}
		maps.Copy(found, details)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var limit *rateLimitError
		if errors.As(err, &limit) {
			_ = saveCooldown(limit.until, time.Now())
		}
		fmt.Fprintf(notices, "spotplay: showing playback without track details: %v\n", err)
	}
	if len(found) == 0 {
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
