package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"spotplay/internal/commands"
)

// catalogPathID returns the validated ID in /PREFIX/{id}/SUFFIX paths.
func catalogPathID(path, prefix, suffix, kind string) string {
	id, hasPrefix := strings.CutPrefix(path, prefix)
	id, hasSuffix := strings.CutSuffix(id, suffix)
	if !hasPrefix || !hasSuffix {
		return ""
	}
	if _, err := commands.SpotifyURI(id, kind, kind); err != nil {
		return ""
	}
	return id
}

func pageParams(r commands.Request) (limit, offset int) {
	limit, _ = strconv.Atoi(r.Query.Get("limit"))
	offset, _ = strconv.Atoi(r.Query.Get("offset"))
	return max(0, limit), max(0, offset)
}

// albumTracks reads one page of an album's tracks, as the album page does.
// Each track carries the album, so a page can be shown on its own.
func (c *pfClient) albumTracks(ctx context.Context, id string, limit, offset int) ([]byte, error) {
	vars := objectMap{"uri": "spotify:album:" + id, "locale": "", "offset": offset, "limit": limit}
	data, err := c.query(ctx, "getAlbum", vars, pfGetAlbum)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	union := object(object(raw["data"])["albumUnion"])
	if text(union["__typename"]) != "Album" {
		return nil, errors.New("album not found")
	}
	album := pfEntityRef(text(union["uri"]))
	album["name"] = text(union["name"])
	if artists := pfArtists(union); artists != nil {
		album["artists"] = artists
	}
	if images := pfImages(union); images != nil {
		album["images"] = images
	}
	tracks := object(union["tracksV2"])
	items := []objectMap{}
	for _, v := range array(tracks["items"]) {
		item := pfTrackItem(object(object(v)["track"]))
		if item == nil {
			continue
		}
		item["album"] = maps.Clone(album)
		items = append(items, item)
	}
	out := objectMap{"items": items}
	if total, ok := playerNumber(tracks["totalCount"]); ok {
		out["total"] = total
		if int64(offset+len(items)) < total && len(items) > 0 {
			out["next"] = true
		}
	}
	return json.Marshal(out)
}

// showEpisodes reads one page of a podcast's episodes, newest first, as the
// podcast page does.
func (c *pfClient) showEpisodes(ctx context.Context, id string, limit, offset int) ([]byte, error) {
	vars := objectMap{
		"uri":    "spotify:show:" + id,
		"offset": offset,
		"limit":  limit,
		// Ratings are only shown to logged-in listeners of the podcast.
		"includeEpisodeContentRatingsV2": false,
	}
	data, err := c.query(ctx, "queryPodcastEpisodes", vars, pfPodcastEpisodes)
	if err != nil {
		return nil, err
	}
	var raw objectMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("Spotify catalog returned an invalid response")
	}
	union := object(object(raw["data"])["podcastUnionV2"])
	if text(union["__typename"]) != "Podcast" {
		return nil, errors.New("podcast not found")
	}
	show := pfEntityRef(text(union["uri"]))
	show["name"] = text(union["name"])
	episodes := object(union["episodesV2"])
	items := []objectMap{}
	for _, v := range array(episodes["items"]) {
		item := pfTrackItem(object(object(object(v)["entity"])["data"]))
		if item == nil {
			continue
		}
		if item["show"] == nil {
			item["show"] = maps.Clone(show)
		}
		items = append(items, item)
	}
	out := objectMap{"items": items}
	if total, ok := playerNumber(episodes["totalCount"]); ok {
		out["total"] = total
		if int64(offset+len(items)) < total && len(items) > 0 {
			out["next"] = true
		}
	}
	return json.Marshal(out)
}

// artistAlbums lists the releases on the artist page: albums, then singles
// and compilations. The page may not list every release of a prolific artist.
func (c *pfClient) artistAlbums(ctx context.Context, id string, limit, offset int) ([]byte, error) {
	union, err := c.artistOverview(ctx, id)
	if err != nil {
		return nil, err
	}
	artist := pfEntityRef(text(union["uri"]))
	artist["name"] = text(object(union["profile"])["name"])
	discography := object(union["discography"])
	var all []objectMap
	for _, group := range []string{"albums", "singles", "compilations"} {
		for _, v := range array(object(discography[group])["items"]) {
			// Each entry lists the editions of one release; the first is the main one.
			releases := array(object(object(v)["releases"])["items"])
			if len(releases) == 0 {
				continue
			}
			if album := pfAlbumItem(object(releases[0]), artist); album != nil {
				all = append(all, album)
			}
		}
	}
	items := all[min(offset, len(all)):]
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	out := objectMap{"items": items, "total": len(all)}
	if items == nil {
		out["items"] = []objectMap{}
	}
	if offset+len(items) < len(all) {
		out["next"] = true
	}
	return json.Marshal(out)
}

// pfAlbumItem maps a discography release to a Web API simplified album.
func pfAlbumItem(d, artist objectMap) objectMap {
	uri := text(d["uri"])
	if pfURIType(uri) != "album" {
		return nil
	}
	album := pfEntityRef(uri)
	album["name"] = text(d["name"])
	album["artists"] = []objectMap{maps.Clone(artist)}
	if kind := strings.ToLower(text(d["type"])); kind != "" {
		album["album_type"] = kind
	}
	if images := pfImages(d); images != nil {
		album["images"] = images
	}
	if n, ok := playerNumber(object(d["tracks"])["totalCount"]); ok {
		album["total_tracks"] = n
	}
	date := object(d["date"])
	if year, ok := playerNumber(date["year"]); ok {
		album["release_date"] = strconv.FormatInt(year, 10)
		month, monthOK := playerNumber(date["month"])
		day, dayOK := playerNumber(date["day"])
		if text(date["precision"]) == "DAY" && monthOK && dayOK {
			album["release_date"] = fmt.Sprintf("%04d-%02d-%02d", year, month, day)
		}
	}
	return album
}
