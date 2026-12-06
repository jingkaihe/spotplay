package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"spotplay/internal/commands"
)

func spotifyHTTP() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

type apiStatusError struct {
	status int
	msg    string
}

func (e *apiStatusError) Error() string {
	return fmt.Sprintf("Spotify HTTP %d: %s", e.status, e.msg)
}

// callWebAPI sends a request to the public Web API, expanding the requests
// spotplay models but Spotify no longer serves to Development Mode apps.
func callWebAPI(ctx context.Context, client *http.Client, base, token string, r commands.Request) ([]byte, error) {
	if r.Method == http.MethodGet && r.Path == "/tracks" {
		// GET /tracks?ids= was removed in February 2026; fetch tracks one by one.
		return lookupTracks(ctx, r, func(ctx context.Context, id string) (objectMap, error) {
			one := commands.Request{Method: http.MethodGet, Path: "/tracks/" + url.PathEscape(id)}
			data, err := callAPI(ctx, client, base, token, one)
			var status *apiStatusError
			if errors.As(err, &status) && status.status == http.StatusNotFound {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			var track objectMap
			if err := json.Unmarshal(data, &track); err != nil {
				return nil, errors.New("Spotify returned an invalid track")
			}
			return track, nil
		})
	}
	if r.Method == http.MethodDelete && r.Path == "/me/player/queue" {
		return nil, errors.New("queue remove needs the web session login or --transport connect: " +
			"the Web API can't remove items from the queue")
	}
	if r.Method == http.MethodGet && artistTopTracksID(r.Path) != "" {
		return nil, errors.New("artist top needs the web session login ('spotplay auth login --mode cookies'): " +
			"Spotify no longer offers artist top tracks to OAuth apps")
	}
	return callAPI(ctx, client, base, token, r)
}

// Never retry a write: Spotify may have accepted it even if the reply was lost.
func callAPI(ctx context.Context, client *http.Client, base, token string, r commands.Request) ([]byte, error) {
	uri := base + r.Path
	if len(r.Query) > 0 {
		uri += "?" + r.Query.Encode()
	}
	var body io.Reader
	if r.Body != nil {
		b, err := json.Marshal(r.Body)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, uri, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Spotify request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, parseRateLimit(resp.Header.Get("Retry-After"), time.Now())
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&payload)
		msg := strings.TrimSpace(oneLine(payload.Error.Message))
		if token != "" {
			msg = strings.ReplaceAll(msg, token, "[redacted]")
		}
		if len(msg) > 400 {
			msg = msg[:400]
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		hint := ""
		switch resp.StatusCode {
		case 401:
			hint = "check your credential or sign in again"
		case 403:
			hint = "check account permissions and token scopes; for OAuth setup see 'spotplay help auth'"
			if strings.HasPrefix(r.Path, "/me/player") {
				hint += "; playback control requires Premium"
			}
		case 404:
			if strings.HasPrefix(r.Path, "/me/player") {
				hint = "open Spotify on a device, then run 'spotplay devices'"
			}
		}
		if hint != "" {
			msg += "; " + hint
		}
		return nil, &apiStatusError{status: resp.StatusCode, msg: msg}
	}
	const maxBody = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, errors.New("Spotify response too large; request a smaller page")
	}
	b = bytes.TrimSpace(b)
	if len(b) != 0 && !json.Valid(b) {
		// Spotify documents 204 for player writes such as queue add, but may
		// answer 200 with an opaque plain-text body. The status already
		// confirms the write, and reporting an error would invite a retry.
		if r.Method != http.MethodGet {
			return nil, nil
		}
		return nil, errors.New("Spotify returned an invalid JSON response")
	}
	return b, nil
}
