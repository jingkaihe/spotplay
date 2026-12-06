package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func TestSearchToQueue(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	const uri = "spotify:track:" + id
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer example-token" || r.Header.Get("Cookie") != "" {
			t.Error("wrong API credentials")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/search":
			if r.URL.Query().Get("q") != "A & B" {
				t.Error("search query not encoded")
			}
			fmt.Fprintf(w, `{"tracks":{"items":[{"name":"Found","artists":[{"name":"Artist"}],"uri":%q}]}}`, uri)
		case "POST /v1/me/player/queue":
			if r.URL.Query().Get("uri") != uri {
				t.Error("wrong queued item")
			}
			w.WriteHeader(204)
		case "PUT /v1/me/player/play":
			var b map[string][]string
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || !reflect.DeepEqual(b["uris"], []string{uri}) || r.Header.Get("Content-Type") != "application/json" {
				t.Error("invalid play request")
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	execute := func(r commands.Request) []byte {
		t.Helper()
		b, err := callAPI(ctx, spotifyHTTP(), srv.URL+"/v1", "example-token", r)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	r, err := testutil.BuildRequest([]string{"search", "A & B"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Render(&out, r, execute(r), false); err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(out.String())
	if !reflect.DeepEqual(fields, []string{"Found", "Artist", uri}) {
		t.Fatalf("search output: %q", out.String())
	}
	for _, args := range [][]string{{"queue", "add", fields[2]}, {"play", fields[2]}} {
		r, err := testutil.BuildRequest(args)
		if err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err := Render(&out, r, execute(r), true); err != nil || out.String() != "null\n" {
			t.Fatalf("mutation JSON: %q, %v", out.String(), err)
		}
	}
}
func TestWriteIgnoresOpaqueSuccessBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "GQ2a7fXk1v")
	}))
	defer srv.Close()
	ctx := context.Background()
	const uri = "spotify:track:3n3Ppam7vgaVa1iaRUc9Lp"
	for _, args := range [][]string{{"queue", "add", uri}, {"next"}} {
		r, err := testutil.BuildRequest(args)
		if err != nil {
			t.Fatal(err)
		}
		b, err := callAPI(ctx, spotifyHTTP(), srv.URL, "example-token", r)
		if err != nil || b != nil {
			t.Fatalf("%v: body %q, error %v", args, b, err)
		}
		var out bytes.Buffer
		if err := Render(&out, r, b, false); err != nil || out.String() != "OK\n" {
			t.Fatalf("%v: output %q, error %v", args, out.String(), err)
		}
	}
	read := commands.Request{Method: http.MethodGet, Path: "/me/player/queue", View: "queue"}
	if _, err := callAPI(ctx, spotifyHTTP(), srv.URL, "example-token", read); err == nil {
		t.Fatal("expected invalid JSON error for a read")
	}
}
func TestAPIErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		hint string
	}{{401, "sign in"}, {403, "Premium"}, {404, "device"}, {429, "retry after 9"}, {503, "503"}} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.Header().Set("Retry-After", "9")
				w.WriteHeader(tc.code)
				io.WriteString(w, `{"error":{"message":"fixture-secret"}}`)
			}))
			defer srv.Close()
			_, err := callAPI(context.Background(), spotifyHTTP(), srv.URL, "fixture-secret", commands.Request{Method: "POST", Path: "/me/player/queue"})
			if err == nil || !strings.Contains(err.Error(), tc.hint) || strings.Contains(err.Error(), "fixture-secret") || calls != 1 {
				t.Fatalf("%d calls; error %v", calls, err)
			}
		})
	}
}
func TestRedirectNoCredentialForward(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("redirect unexpectedly followed") }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 307) }))
	defer srv.Close()
	if _, err := callAPI(context.Background(), spotifyHTTP(), srv.URL, "dummy", commands.Request{Method: "GET", Path: "/me"}); err == nil {
		t.Fatal("expected redirect error")
	}
}
func TestOutputViews(t *testing.T) {
	for _, tc := range []struct {
		view, data string
		want       []string
	}{
		{view: "status", want: []string{"No active playback"}},
		{
			view: "status",
			data: `{
                "device": {"name": "Desk"},
                "is_playing": true,
                "item": {"name": "Song", "duration_ms": 80000},
                "progress_ms": 15000
            }`,
			want: []string{"Playing on Desk", "Song", "0:15 / 1:20"},
		},
		{
			view: "devices",
			data: `{"devices":[{"id":"desk","name":"Speaker","is_active":true}]}`,
			want: []string{"desk", "Speaker", "active"},
		},
		{
			view: "contains",
			data: `[false, true]`,
			want: []string{"false", "id1", "true", "id2"},
		},
		{
			view: "page",
			data: `{
                "items": [null, {"track":{"name":"Liked"}}, {"item":{"name":"In playlist"}}],
                "next": "more"
            }`,
			want: []string{"(unavailable)", "Liked", "In playlist", "--offset 3"},
		},
		{
			view: "queue",
			data: `{"currently_playing":{"name":"First"},"queue":[{"name":"Later"}]}`,
			want: []string{"Now", "First", "Later"},
		},
	} {
		var out bytes.Buffer
		err := Render(&out, commands.Request{View: tc.view, Query: url.Values{"uris": {"id1,id2"}}}, []byte(tc.data), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s: missing %q in %q", tc.view, w, out.String())
			}
		}
	}
}
