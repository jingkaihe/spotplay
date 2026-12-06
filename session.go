package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

const playerOrigin = "https://open.spotify.com/"
const cookieHint = "use your own current sp_dc cookie, or unset the cookie settings and use 'spotplay auth login'"

type webSession struct {
	Token     string `json:"accessToken"`
	Expiry    int64  `json:"accessTokenExpirationTimestampMs"`
	Anonymous *bool  `json:"isAnonymous"`
}

func (s webSession) usable(at time.Time) bool {
	return s.Anonymous != nil && !*s.Anonymous && s.Token != "" && s.Expiry > at.UnixMilli()
}

func tokenResponse(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Scheme == "https" && u.Host == "open.spotify.com" && u.User == nil && (u.Path == "/api/token" || u.Path == "/get_access_token")
}

// Let the normal Spotify page perform sign-in in a fresh, temporary profile.
// Only consume Spotify's own web-session response, not arbitrary request headers.
func browserSession(parent context.Context, cookie string) (webSession, error) {
	ctx, end := context.WithTimeout(parent, 35*time.Second)
	defer end()
	opts := []chromedp.ExecAllocatorOption{chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck, chromedp.Headless, chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.Flag("incognito", true), chromedp.NoInheritEnv}
	var env []string
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "LANG", "SystemRoot", "LOCALAPPDATA", "USERPROFILE", "XDG_RUNTIME_DIR"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	opts = append(opts, chromedp.Env(env...))
	if exe := os.Getenv("SPOTPLAY_BROWSER"); exe != "" {
		opts = append(opts, chromedp.ExecPath(exe))
	}
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	type completion struct {
		id     network.RequestID
		status int64
	}
	ready := make(chan completion, 1)
	pending := map[network.RequestID]int64{}
	err := chromedp.Listen(tab, func(raw any) {
		switch ev := raw.(type) {
		case *network.EventResponseReceived:
			if ev.Response != nil && tokenResponse(ev.Response.URL) {
				pending[ev.RequestID] = ev.Response.Status
			}
		case *network.EventLoadingFinished:
			if status, ok := pending[ev.RequestID]; ok {
				delete(pending, ev.RequestID)
				select {
				case ready <- completion{ev.RequestID, status}:
				default:
				}
			}
		case *network.EventLoadingFailed:
			delete(pending, ev.RequestID)
		}
	})
	if err != nil {
		return webSession{}, fmt.Errorf("could not start an isolated Chrome/Chromium; install Chrome or set SPOTPLAY_BROWSER (%w)", err)
	}
	if _, err := chromedp.Call(tab, network.Enable, network.EnableParams{}); err != nil {
		return webSession{}, errors.New("could not initialize web session")
	}
	yes := true
	if _, err := chromedp.Call(tab, network.SetCookie, network.SetCookieParams{Name: "sp_dc", Value: cookie, URL: playerOrigin, Path: "/", Secure: &yes, HTTPOnly: &yes}); err != nil {
		return webSession{}, errors.New("could not set cookie in the temporary web player")
	}
	nav, err := chromedp.Call(tab, page.Navigate, page.NavigateParams{URL: playerOrigin})
	if err != nil || nav.ErrorText != "" {
		return webSession{}, errors.New("could not open the Spotify web player; check network connectivity")
	}
	select {
	case <-ctx.Done():
		return webSession{}, fmt.Errorf("web player did not return an authenticated session: %w; %s", ctx.Err(), cookieHint)
	case done := <-ready:
		if done.status != 200 {
			return webSession{}, fmt.Errorf("web player declined the session (HTTP %d); %s", done.status, cookieHint)
		}
		body, err := chromedp.Call(tab, network.GetResponseBody, network.GetResponseBodyParams{RequestID: done.id})
		var s webSession
		if err != nil || json.Unmarshal(body.Body, &s) != nil || !s.usable(time.Now()) {
			return webSession{}, fmt.Errorf("web player did not issue a signed-in session; %s", cookieHint)
		}
		return s, nil
	}
}

type cookieCache struct {
	Key     string
	Session webSession
}

func cookieCachePath() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "spotplay", "session.json"), nil
}
func forgetCookieToken() error {
	p, err := cookieCachePath()
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func readPrivate(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return nil, errors.New("credential file must be a regular file readable only by its owner (chmod 600)")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("credential file too large")
	}
	return b, err
}
func storeCookieToken(path string, c cookieCache) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func cookieAccess(ctx context.Context, cookie string, mint func(context.Context, string) (webSession, error)) (string, error) {
	if cookie == "" || len(cookie) > 4096 || (&http.Cookie{Name: "sp_dc", Value: cookie}).Valid() != nil || strings.ContainsAny(cookie, " ,") {
		return "", errors.New("expected the sp_dc cookie value only, not a Cookie header")
	}
	sum := sha256.Sum256([]byte(cookie))
	key := hex.EncodeToString(sum[:])
	path, _ := cookieCachePath()
	if path != "" {
		if b, err := readPrivate(path, 32<<10); err == nil {
			var c cookieCache
			if json.Unmarshal(b, &c) == nil && c.Key == key && c.Session.usable(time.Now().Add(time.Minute)) {
				return c.Session.Token, nil
			}
		}
	}
	s, err := mint(ctx, cookie)
	if err != nil {
		return "", err
	}
	if path != "" {
		_ = storeCookieToken(path, cookieCache{key, s})
	}
	return s.Token, nil
}
func accessToken(ctx context.Context) (string, error) {
	if t := os.Getenv("SPOTPLAY_ACCESS_TOKEN"); t != "" {
		return t, nil
	}
	c, file := os.Getenv("SPOTPLAY_SP_DC"), os.Getenv("SPOTPLAY_COOKIE_FILE")
	if c != "" && file != "" {
		return "", errors.New("set only one of SPOTPLAY_SP_DC and SPOTPLAY_COOKIE_FILE")
	}
	if file != "" {
		b, err := readPrivate(file, 4097)
		if err != nil {
			return "", fmt.Errorf("reading SPOTPLAY_COOKIE_FILE: %w", err)
		}
		c = strings.TrimSpace(string(b))
	}
	if c != "" || file != "" {
		return cookieAccess(ctx, c, browserSession)
	}
	return oauthToken(ctx)
}
