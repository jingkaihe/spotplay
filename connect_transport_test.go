package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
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
	if r.Header.Get("X-Spotify-Connection-Id") != "fixture-connection" {
		t.Error("wrong observer connection")
	}
	var registration map[string]any
	if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
		t.Errorf("decode observer registration: %v", err)
		return
	}
	device := object(registration["device"])
	info := object(device["device_info"])
	capabilities := object(info["capabilities"])
	if capabilities["can_be_player"] != false || capabilities["hidden"] != true ||
		capabilities["needs_full_player_state"] != true {
		t.Error("expected a hidden non-player requesting full player state")
	}
}

func serveDealerWelcome(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Errorf("accept dealer connection: %v", err)
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	const welcome = `{"headers":{"Spotify-Connection-Id":"fixture-connection"}}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(welcome)); err != nil {
		t.Errorf("send dealer welcome: %v", err)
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
		if r.URL.Query().Get("access_token") != auth.AccessToken {
			t.Error("wrong dealer credential")
		}
		handshakes.Add(1)
		serveDealerWelcome(t, w, r)
	})
	mux.HandleFunc(fixtureConnectPath+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+auth.AccessToken ||
			r.Header.Get("Client-Token") != auth.ClientToken {
			t.Error("incorrect Connect credentials")
		}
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
			t.Errorf("unexpected Connect route: %s %s", r.Method, path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	service := fixtureConnectService(server, auth)
	ctx := context.Background()
	snapshot, err := service.readSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Close()
	if snapshot.State["active_device_id"] != "speaker" || handshakes.Load() != 0 || clusters.Load() != 1 {
		t.Error("read-only snapshot should read the cluster without a dealer handshake")
	}

	observer, err := service.attachObserver(ctx)
	if err != nil {
		t.Fatal(err)
	}
	path := "/player/command/from/" + observer.DeviceID + "/to/speaker"
	pause := map[string]any{"command": map[string]any{"endpoint": "pause"}}
	err = observer.Send(ctx, http.MethodPost, path, pause)
	observer.Close()
	observer.Close() // Cleanup must be idempotent.
	if err != nil {
		t.Fatal(err)
	}
	for _, count := range []struct {
		name string
		got  int32
	}{
		{"dealer handshakes", handshakes.Load()},
		{"observer registrations", registrations.Load()},
		{"commands", commands.Load()},
		{"observer deletions", deletions.Load()},
	} {
		if count.got != 1 {
			t.Errorf("%s: got %d, want 1", count.name, count.got)
		}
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
	if !errors.As(err, &limit) || limit.seconds != 15 || strings.Contains(err.Error(), secret) {
		t.Fatal("expected a redacted 429 with the server's 15-second cooldown")
	}
	_, err = service.attachObserver(ctx)
	if err == nil || strings.Contains(err.Error(), secret) || calls.Load() != 2 {
		t.Fatal("unexpected fallback or secret in dealer error")
	}

	privateTestHome(t)
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", secret)
	var out bytes.Buffer
	err = run(ctx, []string{"--transport", "connect", "library", "list"}, &out)
	if err == nil || !strings.Contains(err.Error(), "require the Web API") {
		t.Fatalf("expected a local capability error: %v", err)
	}
}

func TestConnectDealerRejectsCrossServerRedirect(t *testing.T) {
	const credential = "fixture-url-credential"
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("dealer redirect reached the second server")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer destination.Close()

	var redirects atomic.Int32
	dealer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dealer" || r.URL.Query().Get("access_token") != credential {
			t.Error("expected dealer handshake with fixture URL credential")
		}
		redirects.Add(1)
		// A redirect can explicitly copy the credential into its Location query.
		http.Redirect(w, r, destination.URL+"/?"+r.URL.RawQuery, http.StatusTemporaryRedirect)
	}))
	defer dealer.Close()

	service := fixtureConnectService(dealer, connectAuth{AccessToken: credential})
	_, err := service.attachObserver(context.Background())
	if err == nil || strings.Contains(err.Error(), credential) {
		t.Fatal("expected a redacted dealer connection error")
	}
	if got := redirects.Load(); got != 1 {
		t.Fatalf("dealer redirects: got %d, want 1", got)
	}
}
