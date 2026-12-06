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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func TestSearchToQueue(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	const uri = "spotify:track:" + id
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer example-token", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("Cookie"))
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/search":
			assert.Equal(t, "A & B", r.URL.Query().Get("q"))
			fmt.Fprintf(w, `{"tracks":{"items":[{"name":"Found","artists":[{"name":"Artist"}],"uri":%q}]}}`, uri)
		case "POST /v1/me/player/queue":
			assert.Equal(t, uri, r.URL.Query().Get("uri"))
			w.WriteHeader(204)
		case "PUT /v1/me/player/play":
			var b map[string][]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&b))
			assert.Equal(t, []string{uri}, b["uris"])
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			w.WriteHeader(204)
		default:
			assert.Failf(t, "unexpected request", "%s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	execute := func(r commands.Request) []byte {
		t.Helper()
		b, err := callAPI(ctx, spotifyHTTP(), srv.URL+"/v1", "example-token", r)
		require.NoError(t, err)
		return b
	}
	r, err := testutil.BuildRequest([]string{"search", "A & B"})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, Render(&out, r, execute(r), false))
	fields := strings.Fields(out.String())
	require.Equal(t, []string{"Found", "Artist", uri}, fields)
	for _, args := range [][]string{{"queue", "add", fields[2]}, {"play", fields[2]}} {
		r, err := testutil.BuildRequest(args)
		require.NoError(t, err)
		out.Reset()
		require.NoError(t, Render(&out, r, execute(r), true), "%v", args)
		require.Equal(t, "null\n", out.String(), "mutation JSON for %v", args)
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
		require.NoError(t, err)
		b, err := callAPI(ctx, spotifyHTTP(), srv.URL, "example-token", r)
		require.NoError(t, err, "%v", args)
		require.Nil(t, b, "%v", args)
		var out bytes.Buffer
		require.NoError(t, Render(&out, r, b, false), "%v", args)
		require.Equal(t, "OK\n", out.String(), "%v", args)
	}
	read := commands.Request{Method: http.MethodGet, Path: "/me/player/queue", View: "queue"}
	_, err := callAPI(ctx, spotifyHTTP(), srv.URL, "example-token", read)
	require.Error(t, err, "expected invalid JSON error for a read")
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
			req := commands.Request{Method: "POST", Path: "/me/player/queue"}
			_, err := callAPI(context.Background(), spotifyHTTP(), srv.URL, "fixture-secret", req)
			require.ErrorContains(t, err, tc.hint)
			require.NotContains(t, err.Error(), "fixture-secret")
			require.Equal(t, 1, calls)
		})
	}
}
func TestRedirectNoCredentialForward(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Fail(t, "redirect unexpectedly followed")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, 307)
	}))
	defer srv.Close()
	req := commands.Request{Method: "GET", Path: "/me"}
	_, err := callAPI(context.Background(), spotifyHTTP(), srv.URL, "dummy", req)
	require.Error(t, err)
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
		req := commands.Request{View: tc.view, Query: url.Values{"uris": {"id1,id2"}}}
		require.NoError(t, Render(&out, req, []byte(tc.data), false), tc.view)
		for _, w := range tc.want {
			assert.Contains(t, out.String(), w, tc.view)
		}
	}
}
