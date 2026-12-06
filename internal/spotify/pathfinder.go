// Package spotify: catalog operations over the pathfinder GraphQL gateway,
// which is what the Spotify web player itself uses and accepts sp_dc tokens.
package spotify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"spotplay/internal/commands"
)

const pathfinderURL = "https://api-partner.spotify.com/pathfinder/v1/query"
const spclientOrigin = "https://spclient.wg.spotify.com"

// pfTestBase overrides the catalog origins for offline tests; empty in production.
var pfTestBase string

const spdcUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Persisted-query hashes taken from the live web-player bundle. Spotify
// rotates these rarely; spotplay reports a clear error when they change.
const (
	pfSearchTracks    = "b02683192a98dde7966b5e6655a79eeb62713eab703eda9902c932818dd52751"
	pfSearchAlbums    = "202cb3305e31e5a0767ba7925f28bd728cf8f8b0217e6da43909056071cd70e9"
	pfSearchArtists   = "7bf95d754fdbe32c8b161fbbe54d1ae50974900df4dce4c8f1afcbcad153224d"
	pfSearchPlaylists = "d520014e748f9ea44f7707d8df1819867ac1205e8b7f3e28f22fe5fc858921b1"
	pfSearchEpisodes  = "dbc56e15e7c1254f11d499e8647343bbf28a5594e14a8f5c8b1e7eee67a55740"
	pfSearchPodcasts  = "0195d9f61b43606d490bca64c3456e3593528cea6cc05c7e822c7c42beed0f4e"
	pfSearchAudiobook = "746e53ae535715e82f62e7c9d45a40b7eba3f42e458d9b50b839c5b177e079af"
	pfLibrary         = "83c39c86ce0bd2f045ba068154ef1bf7a75483951fa1c7f1bf28a77b9540f38c"
	pfPlaylistContent = "9d10e82a075b6d371a5a8161fc8b1b802ca55971d52bb79d127a0251a432c57e"
	pfAddToPlaylist   = "b907ad6b088d5bf7680fa81198996d58398c2d55dfcdf59fcc959e0be98a418a"
	pfRemoveFromList  = "b907ad6b088d5bf7680fa81198996d58398c2d55dfcdf59fcc959e0be98a418a"
	pfLibraryMutate   = "896ebcb47815681340860d121cb5d494e157e2a78d3950385cd54e0393c67148"
	pfLibraryContains = "134337999233cc6fdd6b1e6dbf94841409f04a946c5c7b744b09ba0dfe5a85ed"
	pfDecorateTracks  = "383de00240775c39a6afe0b1055dc562b2a3930894201f9762f3fc32a74971c7"
	pfGetTrack        = "e7b1bf4e95cb3d733d48b442f93006e9712fd504e8b88d7a82e6e3bac9306a6b"
	pfArtistOverview  = "eafb1620d783ece118e72fbfede2b0064483e029d3c1aafafa1c2de0e25a89e7"
	pfGetAlbum        = "0b6ce3511e1b02e4a40fa95440f992acbe85080eb308af9194322d708fc1914f"
	pfPodcastEpisodes = "3539d746cf882f3909660de40b4ef472b3f5893a0761d617c282541de5d412c5"

	// pfLikedSongsURI is the universal "Liked Songs" alias playlist the web
	// player uses for saved tracks.
	pfLikedSongsURI = "spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ"
)

type pfClient struct {
	http  *http.Client
	token string
	// base overrides the pathfinder origin for tests; empty means production.
	base string
	// tracks, when set, remembers decorated tracks across requests.
	tracks *trackCache
}

func newPFClient(token string) *pfClient {
	return &pfClient{http: spotifyHTTP(), token: token}
}

func (c *pfClient) query(ctx context.Context, op string, variables any, sha string) ([]byte, error) {
	body, err := json.Marshal(objectMap{
		"variables":     variables,
		"operationName": op,
		"extensions": objectMap{
			"persistedQuery": objectMap{"version": 1, "sha256Hash": sha},
		},
	})
	if err != nil {
		return nil, err
	}
	target := pathfinderURL
	if pfTestBase != "" {
		target = pfTestBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Spotify catalog: could not build the request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", spdcUserAgent)
	req.Header.Set("Referer", "https://open.spotify.com/")
	req.Header.Set("Origin", "https://open.spotify.com")
	req.Header.Set("app-platform", "WebPlayer")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Spotify catalog request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, parseRateLimit(resp.Header.Get("Retry-After"), time.Now())
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, errors.New("Spotify catalog response too large or unreadable")
	}
	// GraphQL failures come back with a 4xx status and an errors array in the
	// body; surface the server's message rather than the bare status.
	var envelope struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &envelope) == nil && len(envelope.Errors) > 0 {
		msg := oneLine(envelope.Errors[0].Message)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("Spotify catalog: %s", msg)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Spotify catalog HTTP %d", resp.StatusCode)
	}
	return data, nil
}

// callCatalog routes a catalog request through pathfinder when the token is
// an sp_dc web-player token, which api.spotify.com/v1 rejects by design.
func callCatalog(ctx context.Context, client *http.Client, token string, r commands.Request) ([]byte, error) {
	c := newPFClientWith(token, client)
	switch {
	case r.Method == http.MethodGet && r.Path == "/search":
		return c.search(ctx, r)
	case r.Method == http.MethodGet && r.Path == "/tracks":
		return lookupTracks(ctx, r, c.track)
	case r.Method == http.MethodGet && artistTopTracksID(r.Path) != "":
		return c.artistTopTracks(ctx, artistTopTracksID(r.Path))
	case r.Method == http.MethodGet && catalogPathID(r.Path, "/artists/", "/albums", "artist") != "":
		limit, offset := pageParams(r)
		return c.artistAlbums(ctx, catalogPathID(r.Path, "/artists/", "/albums", "artist"), limit, offset)
	case r.Method == http.MethodGet && catalogPathID(r.Path, "/albums/", "/tracks", "album") != "":
		limit, offset := pageParams(r)
		return c.albumTracks(ctx, catalogPathID(r.Path, "/albums/", "/tracks", "album"), limit, offset)
	case r.Method == http.MethodGet && catalogPathID(r.Path, "/shows/", "/episodes", "show") != "":
		limit, offset := pageParams(r)
		return c.showEpisodes(ctx, catalogPathID(r.Path, "/shows/", "/episodes", "show"), limit, offset)
	case r.Method == http.MethodGet && (r.Path == "/me/tracks" || r.Path == "/me/albums" ||
		r.Path == "/me/shows" || r.Path == "/me/episodes" || r.Path == "/me/audiobooks"):
		return c.library(ctx, r)
	case r.Method == http.MethodGet && r.Path == "/me/playlists":
		return c.playlistPage(ctx, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.Path, "/playlists/") && strings.HasSuffix(r.Path, "/items"):
		return c.playlistItems(ctx, r)
	case r.Method == http.MethodGet && r.Path == "/me/library/contains":
		return c.contains(ctx, r)
	case (r.Method == http.MethodPut || r.Method == http.MethodDelete) && r.Path == "/me/library":
		return c.libraryMutate(ctx, r)
	case r.Method == http.MethodPost && r.Path == "/me/playlists":
		return c.playlistCreate(ctx, r)
	case r.Method == http.MethodPost && strings.HasPrefix(r.Path, "/playlists/") && strings.HasSuffix(r.Path, "/items"):
		return c.playlistAdd(ctx, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.Path, "/playlists/") && strings.HasSuffix(r.Path, "/items"):
		return c.playlistRemove(ctx, r)
	}
	return nil, fmt.Errorf("catalog command %s %s has no sp_dc backend", r.Method, r.Path)
}

func newPFClientWith(token string, client *http.Client) *pfClient {
	if client == nil {
		client = spotifyHTTP()
	}
	return &pfClient{http: client, token: token}
}

func (c *pfClient) search(ctx context.Context, r commands.Request) ([]byte, error) {
	term := r.Query.Get("q")
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	offset, _ := strconv.Atoi(r.Query.Get("offset"))
	vars := objectMap{"searchTerm": term, "offset": offset, "limit": limit}
	var op, sha, section string
	switch r.Query.Get("type") {
	case "track":
		op, sha, section = "searchTracks", pfSearchTracks, "tracksV2"
	case "album":
		op, sha, section = "searchAlbums", pfSearchAlbums, "albumsV2"
	case "artist":
		op, sha, section = "searchArtists", pfSearchArtists, "artists"
	case "playlist":
		op, sha, section = "searchPlaylists", pfSearchPlaylists, "playlists"
	case "episode":
		op, sha, section = "searchEpisodes", pfSearchEpisodes, "episodes"
	case "show":
		op, sha, section = "searchPodcasts", pfSearchPodcasts, "podcasts"
	case "audiobook":
		op, sha, section = "searchAudiobook", pfSearchAudiobook, "audiobooks"
	default:
		return nil, fmt.Errorf("catalog search: unsupported type %q", r.Query.Get("type"))
	}
	data, err := c.query(ctx, op, vars, sha)
	if err != nil {
		return nil, err
	}
	// Normalize to the Web API shape: {"<type>s": {"items": [...]}}.
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	items := c.searchItems(raw, section)
	view := strings.TrimSuffix(r.Query.Get("type"), "s") + "s" // e.g. "tracks"
	if view == "shows" {
		view = "shows"
	}
	page := objectMap{"items": items}
	if len(items) >= limit && limit > 0 {
		page["next"] = true
	}
	return json.Marshal(objectMap{view: page})
}

// searchItems walks a searchV2 section and flattens entities into Web-API-like
// item objects with name, uri, artists and album fields.
func (c *pfClient) searchItems(raw objectMap, section string) []objectMap {
	sv2 := object(object(raw["data"])["searchV2"])
	if sv2 == nil {
		return nil
	}
	sectionData := object(sv2[section])
	var items []any
	if sectionData != nil {
		items = array(sectionData["items"])
	}
	out := make([]objectMap, 0, len(items))
	for _, it := range items {
		m := object(it)
		entity := object(m["item"]) // TrackResponseWrapper
		if entity == nil {
			entity = m // albums/artists/playlists wrap directly in .data
		}
		if entity == nil {
			continue
		}
		d := object(entity["data"])
		if d == nil {
			continue
		}
		if item := pfTrackItem(d); item != nil {
			out = append(out, item)
		}
	}
	return out
}

// pfTrackItem maps a pathfinder entity to the Web API item shape Render
// expects. Fields the entity lacks are omitted rather than zeroed. playcount
// is not a Web API field; only the web player's catalog reports it.
func pfTrackItem(d objectMap) objectMap {
	if d == nil || d["uri"] == nil {
		return nil
	}
	uri := text(d["uri"])
	item := pfEntityRef(uri)
	item["name"] = text(d["name"])
	if item["name"] == "" {
		item["name"] = text(object(d["profile"])["name"])
	}
	if artists := pfArtists(d); artists != nil {
		item["artists"] = artists
	}
	if album := object(d["albumOfTrack"]); album != nil {
		a := pfEntityRef(text(album["uri"]))
		if name := text(album["name"]); name != "" {
			a["name"] = name
		}
		if artists := pfArtists(album); artists != nil {
			a["artists"] = artists
		}
		if images := pfImages(album); images != nil {
			a["images"] = images
		}
		item["album"] = a
	}
	if images := pfImages(d); images != nil {
		item["images"] = images
	}
	for _, key := range []string{"duration", "trackDuration"} {
		v := object(d[key])
		if ms, ok := playerNumber(v["milliseconds"], v["totalMilliseconds"]); ok {
			item["duration_ms"] = ms
			break
		}
	}
	if label := text(object(d["contentRating"])["label"]); label != "" {
		item["explicit"] = label == "EXPLICIT"
	}
	if playable, ok := object(d["playability"])["playable"].(bool); ok {
		item["is_playable"] = playable
	}
	if plays, ok := playerNumber(d["playcount"]); ok {
		item["playcount"] = plays
	}
	// Episodes name their podcast in podcastV2.
	if show := object(object(d["podcastV2"])["data"]); show != nil {
		ref := pfEntityRef(text(show["uri"]))
		ref["name"] = text(show["name"])
		if publisher := pfPublisher(show); publisher != "" {
			ref["publisher"] = publisher
		}
		if images := pfImages(show); images != nil {
			ref["images"] = images
		}
		item["show"] = ref
	}
	if publisher := pfPublisher(d); publisher != "" {
		if item["type"] == "show" {
			item["publisher"] = publisher
		} else if item["show"] == nil {
			item["show"] = objectMap{"name": publisher}
		}
	}
	if iso := text(object(d["releaseDate"])["isoString"]); len(iso) >= 10 {
		item["release_date"] = iso[:10]
	}
	return item
}

// pfPublisher reads a publisher given as a name or as {"name": ...}.
func pfPublisher(d objectMap) string {
	if name := text(d["publisher"]); name != "" {
		return name
	}
	return text(object(d["publisher"])["name"])
}

// pfEntityRef returns the uri, id and type of a well-formed Spotify URI, or
// just the URI (possibly empty) otherwise.
func pfEntityRef(uri string) objectMap {
	ref := objectMap{}
	if uri == "" {
		return ref
	}
	ref["uri"] = uri
	parts := strings.Split(uri, ":")
	if len(parts) == 3 && parts[0] == "spotify" && parts[1] != "" && parts[2] != "" {
		ref["type"], ref["id"] = parts[1], parts[2]
	}
	return ref
}

// pfImages maps an entity's artwork to Web API images, largest first. Albums,
// shows and episodes use coverArt, artists an avatar, and playlists a list of
// image sets of which the first is the cover.
func pfImages(d objectMap) []objectMap {
	art := object(d["coverArt"])
	if art == nil {
		art = object(object(d["visuals"])["avatarImage"])
	}
	if sets := array(object(d["images"])["items"]); art == nil && len(sets) > 0 {
		art = object(sets[0])
	}
	var images []objectMap
	for _, v := range array(art["sources"]) {
		s := object(v)
		url := text(s["url"])
		if !strings.HasPrefix(url, "https://") {
			continue
		}
		image := objectMap{"url": url}
		for _, key := range []string{"height", "width"} {
			if n, ok := playerNumber(s[key]); ok {
				image[key] = n
			}
		}
		images = append(images, image)
	}
	slices.SortStableFunc(images, func(a, b objectMap) int {
		wa, _ := a["width"].(int64)
		wb, _ := b["width"].(int64)
		return cmp.Compare(wb, wa)
	})
	return images
}

// pfArtists reads the artist list from any of the shapes pathfinder uses:
// a bare array, an {items} page, or getTrack's firstArtist/otherArtists split.
func pfArtists(d objectMap) []objectMap {
	var raw []any
	if list := array(d["artists"]); list != nil {
		raw = list
	} else {
		raw = array(object(d["artists"])["items"])
	}
	for _, key := range []string{"firstArtist", "otherArtists"} {
		raw = append(raw, array(object(d[key])["items"])...)
	}
	var artists []objectMap
	for _, v := range raw {
		a := object(v)
		name := text(object(a["profile"])["name"])
		if name == "" {
			continue
		}
		artist := pfEntityRef(text(a["uri"]))
		artist["name"] = name
		artists = append(artists, artist)
	}
	return artists
}

func (c *pfClient) library(ctx context.Context, r commands.Request) ([]byte, error) {
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	offset, _ := strconv.Atoi(r.Query.Get("offset"))
	want := strings.TrimSuffix(strings.TrimPrefix(r.Path, "/me/"), "s")
	// Saved tracks live in theLiked Songs collection playlist, not the library
	// root listing. Other types are filtered from the root items.
	if want == "track" {
		return c.playlistItemsAt(ctx, pfLikedSongsURI, limit, offset)
	}
	vars := objectMap{
		"order": "Recents", "textFilter": "", "limit": pfRootPageSize(limit, offset, want), "offset": pfRootOffset(offset, want),
		"flatten": false, "expandedFolders": []any{}, "folderUri": nil,
		"includeFoldersWhenFlattening": true,
	}
	data, err := c.query(ctx, "libraryV3", vars, pfLibrary)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	page := object(object(object(raw["data"])["me"])["libraryV3"])
	items := make([]objectMap, 0)
	for _, it := range array(page["items"]) {
		wrapper := object(object(it)["item"])
		if wrapper == nil {
			continue
		}
		uri := text(wrapper["_uri"])
		kind := pfURIType(uri)
		if kind == "" {
			continue
		}
		d := object(wrapper["data"])
		typename := text(d["__typename"])
		matched := false
		switch {
		case want == "playlist":
			matched = kind == "playlist"
		case want == "audiobook":
			matched = typename == "Audiobook"
		case want == "show":
			matched = kind == "show" && typename != "Audiobook"
		case want == "episode":
			matched = typename == "Episode"
		default:
			matched = kind == want
		}
		if !matched {
			continue
		}
		item := objectMap{"uri": uri, "name": text(d["name"])}
		if owner := object(d["owner"]); owner != nil {
			item["owner"] = objectMap{"display_name": text(owner["name"])}
		}
		items = append(items, item)
	}
	if want != "playlist" {
		if offset > 0 {
			if offset >= len(items) {
				items = nil
			} else {
				items = items[offset:]
			}
		}
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
	}
	total := 0
	if n, ok := page["totalCount"].(float64); ok {
		total = int(n)
	}
	out := objectMap{"items": items, "total": total}
	if len(items) >= limit && limit > 0 && offset+len(items) < total {
		out["next"] = true
	}
	return json.Marshal(out)
}

// pfRootPageSize widens the root query when filtering by type: matching rows
// may sit behind many non-matching ones, and libraryV3 cannot filter server
// side for albums, shows or audiobooks. Offsets then apply to the filtered
// view, so the whole root is fetched and sliced locally.
func pfRootPageSize(limit, offset int, want string) int {
	if limit <= 0 || want == "playlist" {
		return limit
	}
	return offset + limit + 50
}

func pfRootOffset(offset int, want string) int {
	if want == "playlist" {
		return offset
	}
	return 0
}

func pfURIType(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) != 3 || parts[0] != "spotify" {
		return ""
	}
	switch parts[1] {
	case "playlist":
		return "playlist"
	case "album":
		return "album"
	case "show":
		return "show"
	case "artist":
		return "artist"
	case "collection":
		return "collection"
	default:
		return ""
	}
}

func (c *pfClient) playlistPage(ctx context.Context, r commands.Request) ([]byte, error) {
	return c.library(ctx, r)
}

// playlistItemsAt fetches one page of a playlist (or collection) and maps it
// to the Web API page shape.
func (c *pfClient) playlistItemsAt(ctx context.Context, uri string, limit, offset int) ([]byte, error) {
	vars := objectMap{"uri": uri, "offset": offset, "limit": limit}
	data, err := c.query(ctx, "fetchPlaylistContents", vars, pfPlaylistContent)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	content := object(object(object(object(raw["data"])["playlistV2"])["content"]))
	items := make([]objectMap, 0)
	for _, it := range array(content["items"]) {
		m := object(it)
		wrapper := object(m["itemV2"])
		if wrapper == nil {
			continue
		}
		d := object(wrapper["data"])
		if d == nil {
			continue
		}
		item := pfTrackItem(d)
		if item == nil {
			continue
		}
		if iso := text(object(m["addedAt"])["isoString"]); iso != "" {
			item["added_at"] = iso
		}
		items = append(items, item)
	}
	out := objectMap{"items": items}
	if len(items) >= limit && limit > 0 {
		out["next"] = true
	}
	return json.Marshal(out)
}

func (c *pfClient) playlistItems(ctx context.Context, r commands.Request) ([]byte, error) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.Path, "/playlists/"), "/items")
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	offset, _ := strconv.Atoi(r.Query.Get("offset"))
	return c.playlistItemsAt(ctx, "spotify:playlist:"+id, limit, offset)
}

func (c *pfClient) contains(ctx context.Context, r commands.Request) ([]byte, error) {
	uris := strings.Split(r.Query.Get("uris"), ",")
	if len(uris) == 0 {
		return nil, errors.New("catalog contains: no URIs")
	}
	vars := objectMap{"uris": uris}
	data, err := c.query(ctx, "areEntitiesInLibrary", vars, pfLibraryContains)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	results := make([]bool, 0, len(uris))
	for _, l := range array(object(raw["data"])["lookup"]) {
		d := object(object(l)["data"])
		results = append(results, d != nil && d["saved"] == true)
	}
	if len(results) != len(uris) {
		return nil, errors.New("unexpected library membership response")
	}
	return json.Marshal(results)
}

func (c *pfClient) libraryMutate(ctx context.Context, r commands.Request) ([]byte, error) {
	uris := strings.Split(r.Query.Get("uris"), ",")
	if len(uris) == 0 {
		return nil, errors.New("catalog library: no URIs")
	}
	op := "addToLibrary"
	if r.Method == http.MethodDelete {
		op = "removeFromLibrary"
	}
	_, err := c.query(ctx, op, objectMap{"libraryItemUris": uris}, pfLibraryMutate)
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *pfClient) playlistCreate(ctx context.Context, r commands.Request) ([]byte, error) {
	body := object(r.Body)
	name := text(body["name"])
	if name == "" {
		return nil, errors.New("catalog playlist create: empty name")
	}
	// "public" is not accepted on create: playlists start private and
	// --public flips the published state with a follow-up change.
	values := objectMap{"name": name, "formatAttributes": []any{}, "pictureSize": []any{}}
	if desc := text(body["description"]); desc != "" {
		values["description"] = desc
	}
	payload := objectMap{
		"ops": []any{objectMap{
			"kind": "UPDATE_LIST_ATTRIBUTES",
			"updateListAttributes": objectMap{
				"newAttributes": objectMap{"values": values, "noValue": []any{}},
			},
		}},
	}
	data, err := c.rest(ctx, http.MethodPost, spclientOrigin+"/playlist/v2/playlist", payload)
	if err != nil {
		return nil, err
	}
	var created struct {
		URI      string `json:"uri"`
		Revision string `json:"revision"`
	}
	if json.Unmarshal(data, &created) != nil || created.URI == "" {
		return nil, errors.New("Spotify playlist create: unexpected response")
	}
	if pub, ok := body["public"].(bool); ok && pub {
		pid := strings.TrimPrefix(created.URI, "spotify:playlist:")
		_, err := c.rest(ctx, http.MethodPost, spclientOrigin+"/playlist/v2/playlist/"+pid+"/changes", objectMap{
			"deltas": []any{objectMap{"ops": []any{objectMap{
				"kind": "UPDATE_LIST_ATTRIBUTES",
				"updateListAttributes": objectMap{
					"newAttributes": objectMap{"values": objectMap{"public": true}, "noValue": []any{}},
				},
			}}}},
			"wantResultingRevisions": false, "wantSyncResult": false, "nonces": []any{},
		})
		if err != nil {
			return nil, fmt.Errorf("playlist created but could not publish it: %w", err)
		}
	}
	out := pfEntityRef(created.URI)
	out["name"] = name
	return json.Marshal(out)
}

func (c *pfClient) playlistAdd(ctx context.Context, r commands.Request) ([]byte, error) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.Path, "/playlists/"), "/items")
	uris := commands.BodyURIs(r.Body, "uris")
	if len(uris) == 0 {
		return nil, errors.New("catalog playlist add: no URIs")
	}
	vars := objectMap{
		"playlistUri":      "spotify:playlist:" + id,
		"playlistItemUris": uris,
		"newPosition":      objectMap{"moveType": "BOTTOM_OF_PLAYLIST", "fromUid": nil},
	}
	_, err := c.query(ctx, "addToPlaylist", vars, pfAddToPlaylist)
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *pfClient) playlistRemove(ctx context.Context, r commands.Request) ([]byte, error) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.Path, "/playlists/"), "/items")
	// Removal needs per-item uids, so resolve them from the current contents first.
	data, err := c.query(ctx, "fetchPlaylistContents", objectMap{"uri": "spotify:playlist:" + id, "offset": 0, "limit": 5000}, pfPlaylistContent)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, uri := range commands.BodyURIs(r.Body, "items") {
		if uri != "" {
			want[uri] = true
		}
	}
	var uids []string
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	for _, it := range array(object(object(object(raw["data"])["playlistV2"])["content"])["items"]) {
		m := object(it)
		uri := text(object(object(m["itemV2"])["data"])["uri"])
		if want[uri] {
			if uid := text(m["uid"]); uid != "" {
				uids = append(uids, uid)
			}
		}
	}
	if len(uids) == 0 {
		return nil, errors.New("catalog playlist remove: items not found in playlist")
	}
	vars := objectMap{"playlistUri": "spotify:playlist:" + id, "uids": uids}
	_, err = c.query(ctx, "removeFromPlaylist", vars, pfRemoveFromList)
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *pfClient) rest(ctx context.Context, method string, target string, payload objectMap) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if pfTestBase != "" {
		// Tests replace only the origin; keep the service path.
		target = pfTestBase + strings.TrimPrefix(target, spclientOrigin)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Spotify catalog: could not build the request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", spdcUserAgent)
	req.Header.Set("Referer", "https://open.spotify.com/")
	req.Header.Set("Origin", "https://open.spotify.com")
	req.Header.Set("app-platform", "WebPlayer")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Spotify catalog request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, parseRateLimit(resp.Header.Get("Retry-After"), time.Now())
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, errors.New("Spotify catalog response unreadable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Spotify catalog HTTP %d", resp.StatusCode)
	}
	return data, nil
}
