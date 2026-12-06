package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type oauthTestTransport func(*http.Request) (*http.Response, error)

func (f oauthTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type oauthTestOutput func(string)

func (f oauthTestOutput) Write(p []byte) (int, error) { f(string(p)); return len(p), nil }

func oauthTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "appdata"))
	dir, err := os.UserConfigDir()
	if err != nil || !strings.HasPrefix(dir, home+string(os.PathSeparator)) {
		t.Fatalf("config dir not isolated: %q, %v", dir, err)
	}
	return filepath.Join(dir, "spotplay", "oauth.json")
}

func oauthTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func oauthTestForm(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	if r.Method != "POST" || r.URL.String() != "https://accounts.spotify.com/api/token" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("Authorization") != "" {
		t.Fatal("wrong token request endpoint, method, or headers")
	}
	defer r.Body.Close()
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	return r.PostForm
}

func oauthTestLoginParameters(t *testing.T, raw, redirect string) (state, challenge string) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	state, challenge = q.Get("state"), q.Get("code_challenge")
	const scopes = "user-read-playback-state user-modify-playback-state user-read-currently-playing " +
		"user-library-read user-library-modify user-follow-read user-follow-modify " +
		"playlist-read-private playlist-read-collaborative playlist-modify-public playlist-modify-private"
	want := url.Values{
		"client_id":             {"test-app"},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"scope":                 {scopes},
		"state":                 {state},
		"code_challenge_method": {"S256"},
		"code_challenge":        {challenge},
	}
	if raw != "https://accounts.spotify.com/authorize?"+want.Encode() || challenge == "" {
		t.Fatal("invalid authorization URL")
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(state); err != nil || len(decoded) < 16 {
		t.Fatal("invalid state")
	}
	return state, challenge
}

// Bind an ephemeral loopback port to allow parallel CLI processes without
// borrowing the user's fixed port. The logical Host and redirect URI stay real.
func TestOAuthLoginPKCE(t *testing.T) {
	for _, tc := range []struct {
		name       string
		chrome     bool
		launchFail bool
		denied     bool
	}{
		{name: "print only"},
		{name: "authorization denied", denied: true},
		{name: "open in Chrome", chrome: true},
		{name: "manual fallback", chrome: true, launchFail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := oauthTestHome(t)
			t.Setenv("SPOTPLAY_CLIENT_ID", "test-app")
			var addr, challenge, output string
			const redirect = "http://127.0.0.1:43821/callback"
			listen := func(network, address string) (net.Listener, error) {
				if network != "tcp4" || address != "127.0.0.1:43821" {
					t.Fatal("not binding fixed loopback address")
				}
				l, err := net.Listen(network, "127.0.0.1:0")
				if err == nil {
					addr = l.Addr().String()
				}
				return l, err
			}
			client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			callback := func(query string, status int) {
				t.Helper()
				req, err := http.NewRequest("GET", "http://"+addr+"/callback?"+query, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = "127.0.0.1:43821"
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != status || bytes.Contains(body, []byte("secret")) || resp.Header.Get("Cache-Control") != "no-store" {
					t.Fatalf("unexpected callback response, HTTP %d", resp.StatusCode)
				}
			}
			visit := func(raw string) {
				t.Helper()
				var state string
				state, challenge = oauthTestLoginParameters(t, raw, redirect)
				// Invalid callbacks cannot end the login, even when they carry an error.
				callback("error=secret-denial", 400)
				callback("error=secret-denial&state=wrong", 400)
				callback("state="+state+"&state=wrong&code=secret-forged", 400)
				callback("state="+state+"x&code=secret-forged", 400)
				if tc.denied {
					callback("state="+state+"&error=secret-denial&code=secret-code", 400)
				} else {
					callback("state="+state+"&code=secret-code", 200)
				}
			}
			var printedURL string
			var opened bool
			var openURL func(string) error // nil models the print-only login
			if tc.chrome {
				openURL = func(raw string) error {
					if opened || printedURL == "" || raw != printedURL {
						t.Fatal("expected to open exactly the URL already printed, once")
					}
					opened = true
					if tc.launchFail {
						return errors.New("secret launcher diagnostic: " + raw)
					}
					visit(raw)
					return nil
				}
			}
			out := oauthTestOutput(func(s string) {
				output += s
				switch s {
				case "Logged in to Spotify.\n":
					if _, err := os.Stat(path); err != nil {
						t.Fatal("confirmed login before saving credential")
					}
				case "Could not open Google Chrome. Open the URL above manually.\n":
					if !tc.launchFail || !opened {
						t.Fatal("unexpected launch failure")
					}
					visit(printedURL)
				default:
					raw, ok := strings.CutPrefix(s, "Open this URL to log in to Spotify:\n")
					if !ok || addr == "" || printedURL != "" {
						t.Fatal("expected one login link after binding")
					}
					printedURL = strings.TrimSuffix(raw, "\n")
					if !tc.chrome {
						visit(printedURL)
					}
				}
			})
			exchanges := 0
			transport := oauthTestTransport(func(r *http.Request) (*http.Response, error) {
				exchanges++
				form := oauthTestForm(t, r)
				verifier := form.Get("code_verifier")
				hash := sha256.Sum256([]byte(verifier))
				if len(verifier) < 43 || len(verifier) > 128 || base64.RawURLEncoding.EncodeToString(hash[:]) != challenge || strings.Contains(output, verifier) {
					t.Fatal("invalid or exposed PKCE verifier")
				}
				want := url.Values{"client_id": {"test-app"}, "grant_type": {"authorization_code"}, "code": {"secret-code"}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
				if !reflect.DeepEqual(form, want) {
					t.Fatal("incorrect authorization exchange form")
				}
				return oauthTestResponse(200, `{"token_type":"Bearer","access_token":"secret-access","refresh_token":"secret-refresh","expires_in":3600}`), nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := oauthLoginWith(ctx, out, listen, transport, openURL)
			if opened != tc.chrome {
				t.Fatal("unexpected opener invocation count")
			}
			if strings.Contains(output, "secret") {
				t.Fatal("secret in CLI output")
			}
			if tc.denied {
				if err == nil || strings.Contains(err.Error(), "secret") || exchanges != 0 {
					t.Fatal("invalid denial handling")
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected credential after denial")
				}
				return
			}
			if err != nil || exchanges != 1 {
				t.Fatalf("login: %v (exchanges %d)", err, exchanges)
			}
			if !strings.HasSuffix(output, "Logged in to Spotify.\n") {
				t.Fatal("no login confirmation")
			}
			if tok, err := oauthTokenWith(ctx, oauthTestTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("fresh credential triggered network request")
				return nil, nil
			})); err != nil || tok != "secret-access" {
				t.Fatalf("cached token: %v", err)
			}
			for p, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
				info, err := os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
				if runtime.GOOS != "windows" && info.Mode().Perm() != mode {
					t.Fatalf("mode = %o, want %o", info.Mode().Perm(), mode)
				}
			}
		})
	}
}

func TestOAuthLoginUnavailableAndCanceled(t *testing.T) {
	var out bytes.Buffer
	ctx := context.Background()
	t.Setenv("SPOTPLAY_CLIENT_ID", " ")
	if err := oauthLogin(ctx, &out); err == nil || !strings.Contains(err.Error(), "SPOTPLAY_CLIENT_ID") {
		t.Fatal("missing client ID not diagnosed")
	}
	t.Setenv("SPOTPLAY_CLIENT_ID", "test-app")
	noOpen := func(string) error {
		t.Fatal("attempted a launch without a usable login URL")
		return nil
	}
	busy := func(string, string) (net.Listener, error) { return nil, errors.New("port in use") }
	if err := oauthLoginWith(ctx, &out, busy, nil, noOpen); err == nil || out.Len() != 0 {
		t.Fatal("printed URL without listener")
	}
	var addr string
	listen := func(string, string) (net.Listener, error) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err == nil {
			addr = ln.Addr().String()
		}
		return ln, err
	}
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	if err := oauthLoginWith(ctx, w, listen, nil, noOpen); err == nil || !strings.Contains(err.Error(), "print login URL") {
		t.Fatal("failed to diagnose an unwritable output")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	err := oauthLoginWith(ctx, oauthTestOutput(func(string) { cancel() }), listen, nil, noOpen)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("login cancellation: %v", err)
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatalf("listener not released: %v", err)
	}
	ln.Close()
}

func TestOAuthRefresh(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(fmt.Sprintf("rotate=%t", rotate), func(t *testing.T) {
			path := oauthTestHome(t)
			t.Setenv("SPOTPLAY_CLIENT_ID", "")
			cred := oauthCredential{ClientID: "stored-id", AccessToken: "old", RefreshToken: "original", ExpiresAt: time.Now().Add(10 * time.Second)}
			if err := oauthStore(cred); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			transport := oauthTestTransport(func(r *http.Request) (*http.Response, error) {
				if !reflect.DeepEqual(oauthTestForm(t, r), url.Values{"grant_type": {"refresh_token"}, "client_id": {"stored-id"}, "refresh_token": {"original"}}) {
					t.Fatal("invalid refresh request")
				}
				extra := ""
				if rotate {
					extra = `,"refresh_token":"replacement"`
				}
				return oauthTestResponse(200, `{"access_token":"new","token_type":"Bearer","expires_in":3600`+extra+"}"), nil
			})
			tok, err := oauthTokenWith(context.Background(), transport)
			if err != nil || tok != "new" {
				t.Fatalf("refresh: %v", err)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(before, after) {
				t.Error("credential rewritten in place")
			}
			got, err := oauthLoad()
			if err != nil {
				t.Fatal(err)
			}
			wantRefresh := "original"
			if rotate {
				wantRefresh = "replacement"
			}
			if got.ClientID != "stored-id" || got.AccessToken != "new" || got.RefreshToken != wantRefresh || time.Until(got.ExpiresAt) < 59*time.Minute {
				t.Error("refreshed credential not persisted correctly")
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil || len(entries) != 1 {
				t.Fatal("unexpected files after refresh")
			}
		})
	}
}

func TestOAuthExchangeFailure(t *testing.T) {
	path := oauthTestHome(t)
	cred := oauthCredential{ClientID: "stored", AccessToken: "secret-old", RefreshToken: "secret-refresh", ExpiresAt: time.Now().Add(-time.Hour)}
	if err := oauthStore(cred); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"redirect", 307, "secret-body"}, {"rejected", 400, "secret-body"}, {"malformed", 200, "secret-body"},
		{"too large", 200, strings.Repeat(" ", oauthMaxJSON) + "{}"}, {"no expiry", 200, `{"access_token":"secret-new","token_type":"Bearer"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			tok, err := oauthTokenWith(context.Background(), oauthTestTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if requests != 1 {
					t.Fatal("followed redirect with credentials")
				}
				r.Body.Close()
				resp := oauthTestResponse(tc.status, tc.body)
				resp.Header.Set("Location", "https://example.invalid/secret-location")
				return resp, nil
			}))
			if tok != "" || err == nil || strings.Contains(err.Error(), "secret") || requests != 1 {
				t.Fatal("token failure not handled privately")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("failed refresh altered saved credential")
			}
		})
	}
}

func TestOAuthLogout(t *testing.T) {
	path := oauthTestHome(t)
	if err := oauthLogout(); err != nil {
		t.Fatal(err)
	}
	if _, err := oauthToken(context.Background()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected missing credential")
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created directory without credential")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(path), "keep")
	for _, p := range []string{path, other} {
		if err := os.WriteFile(p, []byte("secret-corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := oauthToken(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("corrupt credential not handled privately")
	}
	for range 2 {
		if err := oauthLogout(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("credential still exists")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("unrelated file removed")
	}
}

func TestOAuthUnsafeStorage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests POSIX permissions and symlinks")
	}
	path := oauthTestHome(t)
	dir := filepath.Dir(path)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	cred := oauthCredential{ClientID: "app", AccessToken: "test-access", RefreshToken: "test-refresh", ExpiresAt: time.Now().Add(time.Hour)}
	if err := oauthStore(cred); err == nil {
		t.Fatal("stored credential through directory symlink")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("wrote outside config directory")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := oauthStore(cred); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := oauthToken(context.Background()); err == nil {
		t.Fatal("accepted readable-by-others credential")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "other.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := oauthToken(context.Background()); err == nil {
		t.Fatal("loaded credential through file symlink")
	}
	if err := oauthLogout(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("logout removed symlink target")
	}
}
