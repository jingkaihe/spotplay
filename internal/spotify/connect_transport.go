package spotify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Spotify's Connect State service; this is not the public /v1/me/player API.
const connectOrigin = "https://spclient.wg.spotify.com/connect-state/v1"
const dealerOrigin = "wss://dealer.spotify.com/"

type connectAuth struct {
	AccessToken string
	ClientToken string
}

type connectService struct {
	http    *http.Client
	base    string
	dealer  string
	auth    connectAuth
	limited bool // One service instance handles one command, including cleanup.
}

type connectController struct {
	State    map[string]any
	DeviceID string
	Close    func()
	service  *connectService
}

func privateConnect(auth connectAuth) *connectService {
	return &connectService{
		http:   spotifyHTTP(),
		base:   connectOrigin,
		dealer: dealerOrigin,
		auth:   auth,
	}
}

func readConnect(ctx context.Context, auth connectAuth) (*connectController, error) {
	return privateConnect(auth).readSnapshot(ctx)
}

func openConnect(ctx context.Context, auth connectAuth) (*connectController, error) {
	return privateConnect(auth).attachObserver(ctx)
}

func (s *connectService) readSnapshot(ctx context.Context) (*connectController, error) {
	raw, err := s.do(ctx, http.MethodGet, "/cluster", "", nil)
	if err != nil {
		return nil, err
	}
	state, err := decodeCluster(raw)
	if err != nil {
		return nil, err
	}
	return &connectController{State: state, Close: func() {}, service: s}, nil
}

// Connect's observer can send commands but cannot play audio. No track-playback
// device is advertised and registering this observer does not transfer playback.
func (s *connectService) attachObserver(ctx context.Context) (*connectController, error) {
	connectionID, disconnect, err := s.openDealer(ctx)
	if err != nil {
		return nil, err
	}

	var id [16]byte
	rand.Read(id[:])
	deviceID := hex.EncodeToString(id[:])
	path := "/devices/hobs_" + deviceID
	raw, err := s.do(ctx, http.MethodPut, path, connectionID, observerRegistration())
	if err != nil {
		disconnect()
		return nil, err
	}
	closeObserver := sync.OnceFunc(func() {
		defer disconnect()
		if s.limited {
			// The dealer disconnect ends the session. Do not send another HTTP
			// request just to unregister in the middle of Spotify's cooldown.
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := s.do(cleanup, http.MethodDelete, path, connectionID, nil)
		var limit *rateLimitError
		if errors.As(err, &limit) {
			_ = saveCooldown(limit.until, time.Now())
		}
	})
	state, err := decodeCluster(raw)
	if err != nil {
		closeObserver()
		return nil, err
	}
	return &connectController{
		State:    state,
		DeviceID: deviceID,
		Close:    closeObserver,
		service:  s,
	}, nil
}

func observerRegistration() map[string]any {
	capabilities := map[string]bool{
		"can_be_player":           false,
		"hidden":                  true,
		"needs_full_player_state": true,
	}
	return map[string]any{
		"member_type": "CONNECT_STATE",
		"device": map[string]any{
			"device_info": map[string]any{"capabilities": capabilities},
		},
	}
}

func decodeCluster(raw []byte) (map[string]any, error) {
	var state map[string]any
	if json.Unmarshal(raw, &state) != nil || state == nil {
		return nil, errors.New("Connect returned an invalid cluster snapshot")
	}
	return state, nil
}

func validConnectPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#%\\") {
		return false
	}
	for _, part := range strings.Split(path[1:], "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (s *connectService) openDealer(ctx context.Context) (string, func(), error) {
	handshake, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// The dealer accepts the bearer on the handshake URL. Never return an error
	// containing that URL or forward it to a redirect destination.
	query := url.Values{"access_token": {s.auth.AccessToken}}
	address := s.dealer + "?" + query.Encode()
	opts := websocket.DialOptions{HTTPClient: s.http}
	conn, resp, err := websocket.Dial(handshake, address, &opts)
	if err != nil {
		if resp != nil && resp.StatusCode == 429 {
			return "", nil, parseRateLimit(resp.Header.Get("Retry-After"), time.Now())
		}
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		return "", nil, errors.New("Spotify Connect dealer rejected or could not establish the connection")
	}
	conn.SetReadLimit(1 << 20)
	_, data, err := conn.Read(handshake)
	if err != nil {
		conn.CloseNow()
		return "", nil, errors.New("Spotify Connect dealer did not send a welcome message")
	}
	var welcome struct {
		Headers map[string]string `json:"headers"`
	}
	_ = json.Unmarshal(data, &welcome)
	for key, value := range welcome.Headers {
		if !strings.EqualFold(key, "Spotify-Connection-Id") {
			continue
		}
		if value != "" && len(value) <= 2048 && !strings.ContainsAny(value, "\r\n") {
			return value, func() { _ = conn.CloseNow() }, nil
		}
	}
	conn.CloseNow()
	return "", nil, errors.New("Spotify Connect dealer welcome did not contain a connection ID")
}

func (c *connectController) Send(ctx context.Context, method, path string, body any) error {
	if c.DeviceID == "" {
		return errors.New("read-only Connect observer cannot send a command")
	}
	_, err := c.service.do(ctx, method, path, "", body)
	return err
}

func (s *connectService) do(ctx context.Context, method, path, connection string, body any) ([]byte, error) {
	if !validConnectPath(path) {
		return nil, errors.New("invalid Connect path")
	}
	var data io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		data = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, data)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.auth.AccessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("app-platform", "WebPlayer")
	if s.auth.ClientToken != "" {
		req.Header.Set("Client-Token", s.auth.ClientToken)
	}
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if connection != "" {
		req.Header.Set("X-Spotify-Connection-Id", connection)
	}
	res, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Spotify Connect HTTP request failed")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 429:
		s.limited = true
		return nil, parseRateLimit(res.Header.Get("Retry-After"), time.Now())
	case res.StatusCode == 401 || res.StatusCode == 403:
		return nil, fmt.Errorf("Spotify Connect HTTP %d: session or command not authorized", res.StatusCode)
	case res.StatusCode < 200 || res.StatusCode >= 300:
		return nil, fmt.Errorf("Spotify Connect HTTP %d (%s)", res.StatusCode, http.StatusText(res.StatusCode))
	}
	const maxSize = 8 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return nil, errors.New("incomplete Spotify Connect response")
	}
	if len(b) > maxSize {
		return nil, errors.New("Spotify Connect response exceeded size limit")
	}
	return b, nil
}
