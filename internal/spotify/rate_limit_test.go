package spotify

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/commands"
	"spotplay/internal/testutil"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		header   string
		seconds  int64
		fallback bool
	}{
		{" 32 ", 32, false},
		{"0", 0, false},
		{now.Add(42 * time.Second).Format(http.TimeFormat), 42, false},
		{now.Add(-time.Second).Format(http.TimeFormat), 0, false},
		{"", 30, true},
		{"garbage", 30, true},
		{"-1", 30, true},
	}
	for _, tc := range cases {
		limit := parseRateLimit(tc.header, now)
		assert.Equal(t, tc.seconds, limit.seconds, "Retry-After %q: seconds", tc.header)
		assert.Equal(t, tc.fallback, limit.estimated, "Retry-After %q: fallback", tc.header)
	}
}

// Emulate separate invocations: the first and second calls have no in-memory
// rate limiter in common. Neither another endpoint nor a write reaches Spotify.
func TestRateLimitAcrossCommands(t *testing.T) {
	testutil.Home(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	send := func(ctx context.Context, r commands.Request) ([]byte, error) {
		return callAPI(ctx, spotifyHTTP(), srv.URL, "dummy", r)
	}
	cases := []struct{ method, path, wantError string }{
		{http.MethodGet, "/me/tracks", "retry after 30"},
		{http.MethodGet, "/me/player/devices", "no request sent"},
		{http.MethodPost, "/me/player/next", "no request sent"},
	}
	for _, tc := range cases {
		req := commands.Request{Method: tc.method, Path: tc.path}
		_, err := withRateLimit(context.Background(), req, false, io.Discard, send)
		require.ErrorContains(t, err, tc.wantError, "%s %s", tc.method, tc.path)
	}
	require.Equal(t, int32(1), calls.Load(), "calls sent during cooldown")
	until, err := ActiveCooldown(time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.Zero(t, until, "expired deadline still active")
}

func TestConcurrentCooldown(t *testing.T) {
	testutil.Home(t)
	now := time.Unix(1500000000, 0)
	var wg sync.WaitGroup
	for _, delay := range []int{90, 30, 38, 30, 91, 12} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, saveCooldown(now.Add(time.Duration(delay)*time.Second), now))
		}()
	}
	wg.Wait()
	end, err := ActiveCooldown(now)
	require.NoError(t, err)
	// A zero delta makes WithinDuration an exact time.Time.Equal check.
	require.WithinDuration(t, now.Add(91*time.Second), end, 0, "longest deadline lost")
	later := now.Add(time.Hour)
	require.NoError(t, saveCooldown(later.Add(time.Minute), later))
	dir, err := cooldownDir(false)
	require.NoError(t, err)
	items, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, items, 1, "expired marker cleanup")
}

func TestWaitRetryBoundAndCancel(t *testing.T) {
	testutil.Home(t)
	ctx := context.Background()
	calls := 0
	read := commands.Request{Method: http.MethodGet}
	write := commands.Request{Method: http.MethodPost}
	rateLimited := func(context.Context, commands.Request) ([]byte, error) {
		calls++
		return nil, parseRateLimit("0", time.Now())
	}
	_, err := withRateLimit(ctx, read, true, io.Discard, rateLimited)
	require.Error(t, err)
	require.Equal(t, 2, calls, "--wait should retry a read once")
	_, err = withRateLimit(ctx, write, true, io.Discard, rateLimited)
	require.Error(t, err, "--wait allowed a write")
	require.Equal(t, 2, calls, "--wait allowed a write")

	now := time.Now()
	deadline := now.Add(100 * time.Millisecond)
	require.NoError(t, saveCooldown(deadline, now))
	readAfterDeadline := func(context.Context, commands.Request) ([]byte, error) {
		assert.False(t, time.Now().Before(deadline), "sent before deadline")
		return []byte("ok"), nil
	}
	var notices bytes.Buffer
	_, err = withRateLimit(ctx, read, true, &notices, readAfterDeadline)
	require.NoError(t, err)
	require.Contains(t, notices.String(), "waiting")

	now = time.Now()
	require.NoError(t, saveCooldown(now.Add(time.Hour), now))
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	_, err = withRateLimit(waitCtx, read, true, io.Discard, rateLimited)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 2, calls, "cancelled wait sent a request")
}

func TestCooldownNoFilesUntilRateLimited(t *testing.T) {
	testutil.Home(t)
	send := func(context.Context, commands.Request) ([]byte, error) { return []byte("ok"), nil }
	read := commands.Request{Method: http.MethodGet}
	data, err := withRateLimit(context.Background(), read, false, io.Discard, send)
	require.NoError(t, err)
	require.Equal(t, "ok", string(data))
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(cache, "spotplay"))
	require.ErrorIs(t, err, os.ErrNotExist, "normal request created cooldown files")
}

func TestCooldownRejectsUnsafeDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permissions and symlinks")
	}
	for _, tc := range []struct {
		name, dir string
		symlink   bool
	}{
		{"shared base", "spotplay", false},
		{"shared marker directory", "spotplay/web-api-backoff", false},
		{"symlink base", "spotplay", true},
		{"symlink marker directory", "spotplay/web-api-backoff", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.Home(t)
			cache, err := os.UserCacheDir()
			require.NoError(t, err)
			dir := filepath.Join(cache, tc.dir)
			require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0700))
			if tc.symlink {
				require.NoError(t, os.Symlink(t.TempDir(), dir))
			} else {
				require.NoError(t, os.Mkdir(dir, 0700))
				require.NoError(t, os.Chmod(dir, 0755))
			}
			now := time.Now()
			_, err = ActiveCooldown(now)
			assert.Error(t, err, "read from an unsafe cooldown directory")
			err = saveCooldown(now.Add(time.Hour), now)
			assert.Error(t, err, "wrote to an unsafe cooldown directory")
		})
	}
}

func TestExecuteCooldownBeforeAuthentication(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	now := time.Now()
	require.NoError(t, saveCooldown(now.Add(time.Minute), now))
	// No OAuth store exists: the cooldown must be checked before resolving a token.
	for _, tc := range []struct {
		transport string
		request   commands.Request
	}{
		{"auto", commands.Request{Method: http.MethodGet, Path: "/me/tracks"}},
		{"connect", commands.Request{Method: http.MethodGet, Path: "/me/player/devices"}},
		{"web", commands.Request{Method: http.MethodPost, Path: "/me/player/next"}},
	} {
		_, err := Execute(t.Context(), tc.request, tc.transport, false, io.Discard)
		assert.ErrorContains(t, err, "no request sent", "%s %s", tc.transport, tc.request.Path)
	}
}

func TestEmptyLibraryPage(t *testing.T) {
	page := commands.Request{View: "page", Path: "/me/tracks"}
	cases := []struct {
		body, want string
		wantError  bool
	}{
		{`{"items":[]}`, "No saved tracks on this page.", false},
		{`{"items":[{"track":{"name":"  "}}]}`, "(unavailable)", false},
		{`{}`, "expected a page", true},
		{"", "expected a page", true},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		err := Render(&out, page, []byte(tc.body), false)
		if tc.wantError {
			require.Error(t, err, "library page %q: output %q", tc.body, out.String())
		} else {
			require.NoError(t, err, "library page %q", tc.body)
		}
		got := out.String()
		if err != nil {
			got = err.Error()
		}
		assert.Contains(t, got, tc.want, "library page %q", tc.body)
	}
}
