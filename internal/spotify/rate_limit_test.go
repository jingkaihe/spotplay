package spotify

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
		if limit.seconds != tc.seconds || limit.estimated != tc.fallback {
			t.Errorf("Retry-After %q: got %d seconds (fallback %t), want %d (fallback %t)",
				tc.header, limit.seconds, limit.estimated, tc.seconds, tc.fallback)
		}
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
		if err == nil || !strings.Contains(err.Error(), tc.wantError) {
			t.Fatalf("%s %s: got %v, want %q", tc.method, tc.path, err, tc.wantError)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("sent %d calls during cooldown", calls.Load())
	}
	if until, err := ActiveCooldown(time.Now().Add(time.Minute)); err != nil || !until.IsZero() {
		t.Fatalf("expired deadline still active: %v %v", until, err)
	}
}

func TestConcurrentCooldown(t *testing.T) {
	testutil.Home(t)
	now := time.Unix(1500000000, 0)
	var wg sync.WaitGroup
	for _, delay := range []int{90, 30, 38, 30, 91, 12} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := saveCooldown(now.Add(time.Duration(delay)*time.Second), now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if end, err := ActiveCooldown(now); err != nil || !end.Equal(now.Add(91*time.Second)) {
		t.Fatalf("longest deadline lost: %v, %v", end, err)
	}
	later := now.Add(time.Hour)
	if err := saveCooldown(later.Add(time.Minute), later); err != nil {
		t.Fatal(err)
	}
	dir, err := cooldownDir(false)
	if err != nil {
		t.Fatal(err)
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 1 {
		t.Fatalf("expired marker cleanup: %d; %v", len(items), err)
	}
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
	if err == nil || calls != 2 {
		t.Fatalf("got %v; sent %d reads", err, calls)
	}
	_, err = withRateLimit(ctx, write, true, io.Discard, rateLimited)
	if err == nil || calls != 2 {
		t.Fatal("--wait allowed a write")
	}

	now := time.Now()
	deadline := now.Add(100 * time.Millisecond)
	if err := saveCooldown(deadline, now); err != nil {
		t.Fatal(err)
	}
	readAfterDeadline := func(context.Context, commands.Request) ([]byte, error) {
		if time.Now().Before(deadline) {
			t.Error("sent before deadline")
		}
		return []byte("ok"), nil
	}
	var notices bytes.Buffer
	_, err = withRateLimit(ctx, read, true, &notices, readAfterDeadline)
	if err != nil || !strings.Contains(notices.String(), "waiting") {
		t.Fatalf("wait: %v %v", err, notices.String())
	}

	now = time.Now()
	if err := saveCooldown(now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	_, err = withRateLimit(waitCtx, read, true, io.Discard, rateLimited)
	if !errors.Is(err, context.DeadlineExceeded) || calls != 2 {
		t.Fatalf("cancelled wait: %v, calls %d", err, calls)
	}
}

func TestCooldownNoFilesUntilRateLimited(t *testing.T) {
	testutil.Home(t)
	send := func(context.Context, commands.Request) ([]byte, error) { return []byte("ok"), nil }
	data, err := withRateLimit(context.Background(), commands.Request{Method: http.MethodGet}, false, io.Discard, send)
	if err != nil || string(data) != "ok" {
		t.Fatalf("read: got %q, %v", data, err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, "spotplay")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("normal request created cooldown files")
	}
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
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cache, tc.dir)
			if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.symlink {
				err = os.Symlink(t.TempDir(), dir)
			} else {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				err = os.Chmod(dir, 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if _, err := ActiveCooldown(now); err == nil {
				t.Error("read from an unsafe cooldown directory")
			}
			if err := saveCooldown(now.Add(time.Hour), now); err == nil {
				t.Error("wrote to an unsafe cooldown directory")
			}
		})
	}
}

func TestExecuteCooldownBeforeAuthentication(t *testing.T) {
	testutil.Home(t)
	testutil.NoHTTP(t)
	now := time.Now()
	if err := saveCooldown(now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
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
		if err == nil || !strings.Contains(err.Error(), "no request sent") {
			t.Errorf("%s %s: %v", tc.transport, tc.request.Path, err)
		}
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
		if (err != nil) != tc.wantError {
			t.Fatalf("library page %q: unexpected result: %q, %v", tc.body, out.String(), err)
		}
		got := out.String()
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, tc.want) {
			t.Errorf("library page %q: got %q, want %q", tc.body, got, tc.want)
		}
	}
}
