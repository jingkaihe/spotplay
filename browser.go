package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

const playerOrigin = "https://open.spotify.com/"
const cookieHint = "run 'spotplay auth' to sign in again, or refresh your explicitly supplied sp_dc cookie; OAuth is available via 'spotplay auth --mode oauth'"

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
	return runBrowserSession(parent, "", "", cookie, false)
}

func browserSignIn(ctx context.Context, browser, profileDir string, out io.Writer) (webSession, error) {
	if _, err := fmt.Fprintln(out, "In the dedicated spotplay browser window, click Log in and sign in to Spotify. Leave the window open until the CLI confirms."); err != nil {
		return webSession{}, err
	}
	return runBrowserSession(ctx, browser, profileDir, "", true)
}

func browserReuse(ctx context.Context, browser, profileDir string) (webSession, error) {
	return runBrowserSession(ctx, browser, profileDir, "", false)
}

func browserPath(name string) (string, error) {
	if path := os.Getenv("SPOTPLAY_BROWSER"); path != "" {
		return exec.LookPath(path)
	}
	// Use the driver's auto-detection for explicitly supplied env/file cookies.
	if name == "" {
		return "", nil
	}
	var names []string
	switch name {
	case "chrome":
		names = []string{"google-chrome", "google-chrome-stable", "chrome"}
	case "chromium":
		names = []string{"chromium", "chromium-browser"}
	default:
		return "", fmt.Errorf("unsupported browser %q; choose chrome or chromium", name)
	}
	switch runtime.GOOS {
	case "darwin":
		bundle, exe := "Google Chrome", "Google Chrome"
		if name == "chromium" {
			bundle, exe = "Chromium", "Chromium"
		}
		for _, root := range []string{"/Applications", filepath.Join(os.Getenv("HOME"), "Applications")} {
			names = append(names, filepath.Join(root, bundle+".app", "Contents", "MacOS", exe))
		}
	case "windows":
		app := filepath.Join("Google", "Chrome")
		if name == "chromium" {
			app = "Chromium"
		}
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if root := os.Getenv(key); root != "" {
				names = append(names, filepath.Join(root, app, "Application", "chrome.exe"))
			}
		}
	}
	for _, candidate := range names {
		if p, err := exec.LookPath(candidate); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found: install it or set SPOTPLAY_BROWSER to the executable path", name)
}

func runBrowserSession(parent context.Context, browser, profileDir, cookie string, interactive bool) (webSession, error) {
	exe, err := browserPath(browser)
	if err != nil {
		return webSession{}, err
	}
	wait := 35 * time.Second
	if interactive {
		wait = 5 * time.Minute
	}
	ctx, end := context.WithTimeout(parent, wait)
	defer end()
	opts := []chromedp.ExecAllocatorOption{chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck, chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.NoInheritEnv}
	if !interactive {
		opts = append(opts, chromedp.Headless)
	}
	if profileDir != "" {
		opts = append(opts, chromedp.UserDataDir(profileDir))
	} else {
		opts = append(opts, chromedp.Flag("incognito", true))
	}
	var env []string
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "LANG", "SystemRoot", "LOCALAPPDATA", "USERPROFILE", "XDG_RUNTIME_DIR", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	opts = append(opts, chromedp.Env(env...))
	if exe != "" {
		opts = append(opts, chromedp.ExecPath(exe))
	}
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	session, err := sessionFromPage(tab, cookie, playerOrigin, tokenResponse, interactive)
	if err == nil && profileDir != "" { // Flush the browser's own cookie store before reusing its profile.
		closing, stop := context.WithTimeout(tab, 5*time.Second)
		defer stop()
		if err := chromedp.Cancel(closing); err != nil {
			return webSession{}, fmt.Errorf("could not close the spotplay browser cleanly: %w", err)
		}
	}
	return session, err
}

// Only the test harness substitutes a local fixture for the production origin.
func sessionFromPage(tab context.Context, cookie, origin string, matches func(string) bool, interactive bool) (webSession, error) {
	type completion struct {
		id     network.RequestID
		status int64
	}
	ready := make(chan completion, 8)
	pending := map[network.RequestID]int64{}
	err := chromedp.Listen(tab, func(raw any) {
		switch ev := raw.(type) {
		case *network.EventResponseReceived:
			if ev.Response != nil && matches(ev.Response.URL) {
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
	if cookie != "" {
		yes := true
		if _, err := chromedp.Call(tab, network.SetCookie, network.SetCookieParams{Name: "sp_dc", Value: cookie, URL: origin, Path: "/", Secure: &yes, HTTPOnly: &yes}); err != nil {
			return webSession{}, errors.New("could not set cookie in the temporary web player")
		}
	}
	nav, err := chromedp.Call(tab, page.Navigate, page.NavigateParams{URL: origin})
	if err != nil || nav.ErrorText != "" {
		return webSession{}, errors.New("could not open the Spotify web player; check network connectivity")
	}
	detached, err := chromedp.Detached(tab)
	if err != nil {
		return webSession{}, err
	}
	for {
		select {
		case <-detached:
			return webSession{}, errors.New("Spotify window closed before sign-in completed")
		case <-tab.Done():
			return webSession{}, fmt.Errorf("web player did not return an authenticated session: %w; %s", tab.Err(), cookieHint)
		case done := <-ready:
			if done.status != 200 {
				if interactive && done.status == 401 {
					continue
				}
				return webSession{}, fmt.Errorf("web player declined the session (HTTP %d); %s", done.status, cookieHint)
			}
			body, err := chromedp.Call(tab, network.GetResponseBody, network.GetResponseBodyParams{RequestID: done.id})
			if err != nil && interactive {
				continue
			} // A sign-in redirect can discard an earlier anonymous page's response.
			var s webSession
			if err == nil && json.Unmarshal(body.Body, &s) == nil && s.usable(time.Now()) {
				return s, nil
			}
			if !interactive || s.Anonymous == nil || !*s.Anonymous {
				return webSession{}, fmt.Errorf("web player did not issue a signed-in session; %s", cookieHint)
			}
		}
	}
}
