package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func privateTestHome(t *testing.T) {
	t.Helper()
	oauthTestHome(t)
	home := os.Getenv("HOME")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "local"))
	p, err := cookieCachePath()
	if err != nil || !strings.HasPrefix(p, home+string(os.PathSeparator)) {
		t.Fatal("test cache not isolated")
	}
	for _, k := range []string{"SPOTPLAY_ACCESS_TOKEN", "SPOTPLAY_SP_DC", "SPOTPLAY_COOKIE_FILE"} {
		t.Setenv(k, "")
	}
}
func TestWebSessionPolicy(t *testing.T) {
	now := time.Now()
	yes, no := true, false
	for _, s := range []webSession{{"abc", now.Add(time.Hour).UnixMilli(), nil}, {"abc", now.Add(time.Hour).UnixMilli(), &yes}, {"", now.Add(time.Hour).UnixMilli(), &no}, {"abc", now.UnixMilli(), &no}} {
		if s.usable(now) {
			t.Fatal("accepted an unusable session")
		}
	}
	for u, want := range map[string]bool{"https://open.spotify.com/api/token?version=1": true, "https://open.spotify.com/get_access_token": true, "https://open.spotify.com.other.example/api/token": false, "http://open.spotify.com/api/token": false, "https://open.spotify.com/fake": false, "https://open.spotify.com@other.example/api/token": false} {
		if tokenResponse(u) != want {
			t.Errorf("tokenResponse(%s) != %v", u, want)
		}
	}
}
func TestCookieCacheAndLogout(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	n := 0
	no := false
	mint := func(_ context.Context, c string) (webSession, error) {
		n++
		return webSession{"derived", time.Now().Add(time.Hour).UnixMilli(), &no}, nil
	}
	for _, c := range []string{"session-A", "session-A", "session-B"} {
		got, err := cookieAccess(ctx, c, mint)
		if err != nil || got != "derived" {
			t.Fatalf("access: %v", err)
		}
	}
	if n != 2 {
		t.Fatalf("mint count: %d", n)
	}
	p, _ := cookieCachePath()
	b, err := readPrivate(p, 32000)
	if err != nil || bytes.Contains(b, []byte("session-B")) {
		t.Fatalf("raw cookie in cache or unsafe cache: %v", err)
	}
	t.Setenv("SPOTPLAY_SP_DC", "session-B")
	got, err := accessToken(ctx)
	if got != "derived" || err != nil {
		t.Fatalf("cached env cookie: %v", err)
	}
	var out bytes.Buffer
	if err := run(ctx, []string{"auth", "logout"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cached token remains")
	}
}
func TestAuthInput(t *testing.T) {
	privateTestHome(t)
	ctx := context.Background()
	var out bytes.Buffer
	if err := run(ctx, []string{"search", "help"}, &out); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("search term routed incorrectly: %v", err)
	}
	if err := run(ctx, []string{"help", "auth"}, &out); err != nil || !strings.Contains(out.String(), oauthRedirectURI) {
		t.Fatalf("help: %v", err)
	}
	fn := func(context.Context, string) (webSession, error) {
		t.Fatal("invalid cookie caused browser launch")
		return webSession{}, nil
	}
	for _, c := range []string{"", "sp_dc=secret", "x; y=z", "a\nb", "a b", strings.Repeat("a", 4097)} {
		if _, e := cookieAccess(ctx, c, fn); e == nil {
			t.Error("accepted malformed cookie")
		}
	}
	file := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPOTPLAY_COOKIE_FILE", file)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := accessToken(ctx); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatal("public cookie file accepted")
		}
	}
	t.Setenv("SPOTPLAY_SP_DC", "secret")
	if _, err := accessToken(ctx); err == nil {
		t.Fatal("ambiguous cookie settings accepted")
	}
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "provided")
	if got, err := accessToken(ctx); got != "provided" || err != nil {
		t.Fatal("explicit access token did not take precedence")
	}
}
func TestSpotifyURIValidation(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	for _, arg := range []string{id, "spotify:track:" + id, "https://open.spotify.com/intl-de/track/" + id + "?si=share"} {
		got, err := spotifyURI(arg, "track", "track")
		if err != nil || got != "spotify:track:"+id {
			t.Fatalf("%s: %v", arg, err)
		}
	}
	for _, arg := range []string{"https://open.spotify.com.other.test/track/" + id, "http://open.spotify.com/track/" + id, "spotify:track:short", "spotify:album:" + id, "https://user@open.spotify.com/track/" + id} {
		if _, e := spotifyURI(arg, "track", "track"); e == nil {
			t.Errorf("accepted %s", arg)
		}
	}
	if got, err := spotifyURI("spotify:user:spotify", "", "user"); err != nil || got != "spotify:user:spotify" {
		t.Fatal("legacy user ID rejected")
	}
}
