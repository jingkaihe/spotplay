package spotify

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func TestRedirectNoCredentialForward(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Fail(t, "redirect unexpectedly followed")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer dummy")
	resp, err := spotifyHTTP().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
}

func TestRenderMutation(t *testing.T) {
	const uri = "spotify:track:3n3Ppam7vgaVa1iaRUc9Lp"
	for _, args := range [][]string{{"queue", "add", uri}, {"play", uri}, {"next"}} {
		r, err := testutil.BuildRequest(args)
		require.NoError(t, err)
		var out bytes.Buffer
		require.NoError(t, Render(&out, r, nil, false), "%v", args)
		assert.Equal(t, "OK\n", out.String(), "%v", args)
		out.Reset()
		require.NoError(t, Render(&out, r, nil, true), "%v", args)
		assert.Equal(t, "null\n", out.String(), "mutation JSON for %v", args)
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
		req := commands.Request{View: tc.view, Query: url.Values{"uris": {"id1,id2"}}}
		require.NoError(t, Render(&out, req, []byte(tc.data), false), tc.view)
		for _, w := range tc.want {
			assert.Contains(t, out.String(), w, tc.view)
		}
	}
}
