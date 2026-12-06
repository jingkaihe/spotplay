package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fixtureConnectPath = "/connect-state/v1"

func fixtureConnectService(server *httptest.Server, auth connectAuth) connectService {
	return connectService{
		http:   spotifyHTTP(),
		base:   server.URL + fixtureConnectPath,
		dealer: "ws" + strings.TrimPrefix(server.URL, "http") + "/dealer",
		auth:   auth,
	}
}

func checkObserverRegistration(t *testing.T, r *http.Request) {
	t.Helper()
	assert.Equal(t, "fixture-connection", r.Header.Get("X-Spotify-Connection-Id"))
	var registration map[string]any
	err := json.NewDecoder(r.Body).Decode(&registration)
	if !assert.NoError(t, err, "decode observer registration") {
		return
	}
	device := object(registration["device"])
	info := object(device["device_info"])
	capabilities := object(info["capabilities"])
	want := objectMap{
		"can_be_player":           false,
		"hidden":                  true,
		"needs_full_player_state": true,
	}
	assert.Subset(t, capabilities, want,
		"expected a hidden non-player requesting full player state")
}

func serveDealerWelcome(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if !assert.NoError(t, err, "accept dealer connection") {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	const welcome = `{"headers":{"Spotify-Connection-Id":"fixture-connection"}}`
	err = conn.Write(ctx, websocket.MessageText, []byte(welcome))
	if !assert.NoError(t, err, "send dealer welcome") {
		return
	}
	_, _, _ = conn.Read(ctx) // Hold the connection until the observer closes it.
}

// The fake dealer and spclient run on loopback; no real device is registered.
func TestConnectWire(t *testing.T) {
	auth := connectAuth{AccessToken: "test-bearer", ClientToken: "client-fixture"}
	var handshakes, clusters, registrations, commands, deletions atomic.Int32
	const cluster = `{
		"active_device_id":"speaker",
		"devices":{"speaker":{"name":"Kitchen","device_type":"speaker"}},
		"player_state":{}
	}`
	mux := http.NewServeMux()
	mux.HandleFunc("/dealer", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, auth.AccessToken, r.URL.Query().Get("access_token"),
			"wrong dealer credential")
		handshakes.Add(1)
		serveDealerWelcome(t, w, r)
	})
	mux.HandleFunc(fixtureConnectPath+"/", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+auth.AccessToken, r.Header.Get("Authorization"))
		assert.Equal(t, auth.ClientToken, r.Header.Get("Client-Token"))
		path := strings.TrimPrefix(r.URL.Path, fixtureConnectPath)
		observerPath := strings.HasPrefix(path, "/devices/hobs_")
		commandPath := strings.HasPrefix(path, "/player/command/from/") && strings.HasSuffix(path, "/to/speaker")
		switch {
		case r.Method == http.MethodGet && path == "/cluster":
			clusters.Add(1)
			io.WriteString(w, cluster)
		case r.Method == http.MethodPut && observerPath:
			checkObserverRegistration(t, r)
			registrations.Add(1)
			io.WriteString(w, cluster)
		case r.Method == http.MethodDelete && observerPath:
			deletions.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && commandPath:
			commands.Add(1)
			w.WriteHeader(http.StatusAccepted)
		default:
			assert.Failf(t, "unexpected Connect route", "%s %s", r.Method, path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	service := fixtureConnectService(server, auth)
	ctx := context.Background()
	snapshot, err := service.readSnapshot(ctx)
	require.NoError(t, err)
	snapshot.Close()
	assert.Equal(t, "speaker", snapshot.State["active_device_id"])
	assert.Zero(t, handshakes.Load(), "read-only snapshot made a dealer handshake")
	assert.Equal(t, int32(1), clusters.Load())

	observer, err := service.attachObserver(ctx)
	require.NoError(t, err)
	path := "/player/command/from/" + observer.DeviceID + "/to/speaker"
	pause := map[string]any{"command": map[string]any{"endpoint": "pause"}}
	err = observer.Send(ctx, http.MethodPost, path, pause)
	observer.Close()
	observer.Close() // Cleanup must be idempotent.
	require.NoError(t, err)
	for _, count := range []struct {
		name string
		got  int32
	}{
		{"dealer handshakes", handshakes.Load()},
		{"observer registrations", registrations.Load()},
		{"commands", commands.Load()},
		{"observer deletions", deletions.Load()},
	} {
		assert.Equal(t, int32(1), count.got, count.name)
	}
}

func TestConnectNoFallback(t *testing.T) {
	const secret = "must-not-leak"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/dealer" {
			http.Error(w, secret, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Retry-After", "15")
		http.Error(w, secret, http.StatusTooManyRequests)
	}))
	defer server.Close()
	service := fixtureConnectService(server, connectAuth{AccessToken: secret})
	ctx := context.Background()
	_, err := service.readSnapshot(ctx)
	var limit *rateLimitError
	require.ErrorAs(t, err, &limit)
	require.Equal(t, int64(15), limit.seconds, "server's cooldown not honoured")
	require.NotContains(t, err.Error(), secret)
	_, err = service.attachObserver(ctx)
	require.Error(t, err)
	require.NotContains(t, err.Error(), secret)
	require.Equal(t, int32(2), calls.Load(), "unexpected fallback after the dealer error")
}

func TestConnectDealerRejectsCrossServerRedirect(t *testing.T) {
	const credential = "fixture-url-credential"
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		assert.Fail(t, "dealer redirect reached the second server")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer destination.Close()

	var redirects atomic.Int32
	dealer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/dealer", r.URL.Path)
		assert.Equal(t, credential, r.URL.Query().Get("access_token"))
		redirects.Add(1)
		// A redirect can explicitly copy the credential into its Location query.
		http.Redirect(w, r, destination.URL+"/?"+r.URL.RawQuery, http.StatusTemporaryRedirect)
	}))
	defer dealer.Close()

	service := fixtureConnectService(dealer, connectAuth{AccessToken: credential})
	_, err := service.attachObserver(context.Background())
	require.Error(t, err)
	require.NotContains(t, err.Error(), credential)
	require.Equal(t, int32(1), redirects.Load())
}
