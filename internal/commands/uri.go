package commands

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var contentID = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
var userID = regexp.MustCompile(`^[[:alnum:]_.-]{1,128}$`)
var localePart = regexp.MustCompile(`^intl-[A-Za-z-]+$`)

// SpotifyURI accepts share links (including locale prefixes), URIs and typed IDs.
// It never follows user-supplied links or inserts unvalidated text into paths.
func SpotifyURI(raw, defaultKind string, allowed ...string) (string, error) {
	raw = strings.TrimSpace(raw)
	kind, id := defaultKind, raw
	switch {
	case strings.HasPrefix(raw, "spotify:"):
		parts := strings.Split(raw, ":")
		if len(parts) != 3 {
			return "", errors.New("expected spotify:TYPE:ID")
		}
		kind, id = parts[1], parts[2]
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host != "open.spotify.com" || u.User != nil {
			return "", errors.New("expected an https://open.spotify.com share link")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 3 && localePart.MatchString(parts[0]) {
			parts = parts[1:]
		}
		if len(parts) != 2 {
			return "", errors.New("expected a Spotify link containing TYPE/ID")
		}
		kind, id = parts[0], parts[1]
	}
	if !slices.Contains(allowed, kind) {
		return "", fmt.Errorf("expected a Spotify URI or URL of type %s", strings.Join(allowed, ", "))
	}
	if kind == "user" {
		if !userID.MatchString(id) {
			return "", errors.New("invalid Spotify user ID")
		}
	} else if !contentID.MatchString(id) {
		return "", errors.New("expected a 22-character Spotify content ID")
	}
	return "spotify:" + kind + ":" + id, nil
}
