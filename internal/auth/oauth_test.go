package auth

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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

type oauthTestTransport func(*http.Request) (*http.Response, error)

func (f oauthTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type oauthTestOutput func(string)

func (f oauthTestOutput) Write(p []byte) (int, error) { f(string(p)); return len(p), nil }

func oauthTestHome(t *testing.T) string {
	t.Helper()
	testutil.Home(t)
	dir, err := os.UserConfigDir()
	require.NoError(t, err)
	return filepath.Join(dir, "spotplay", "oauth.json")
}

func oauthTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// oauthTestForm runs inside RoundTrip, so it reports failures with assert
// rather than stopping the test goroutine.
func oauthTestForm(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	assert.Equal(t, http.MethodPost, r.Method)
	assert.Equal(t, "https://accounts.spotify.com/api/token", r.URL.String())
	assert.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
	assert.Empty(t, r.Header.Get("Authorization"))
	defer r.Body.Close()
	assert.NoError(t, r.ParseForm())
	return r.PostForm
}

func oauthTestLoginParameters(t *testing.T, raw, redirect string) (state, challenge string) {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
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
	require.Equal(t, "https://accounts.spotify.com/authorize?"+want.Encode(), raw)
	require.NotEmpty(t, challenge)
	decoded, err := base64.RawURLEncoding.DecodeString(state)
	require.NoError(t, err, "invalid state")
	require.GreaterOrEqual(t, len(decoded), 16, "state too short")
	return state, challenge
}

// Bind an ephemeral loopback port to allow parallel CLI processes without
// borrowing the user's fixed port. The logical Host and redirect URI stay real.
func TestOAuthLoginPKCE(t *testing.T) {
	for _, tc := range []struct {
		name   string
		denied bool
	}{
		{name: "print only"},
		{name: "authorization denied", denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := oauthTestHome(t)
			var addr, challenge, output string
			const redirect = "http://127.0.0.1:43821/callback"
			// oauthLoginWith calls listen and writes to out on the calling
			// goroutine, so they may stop the test with require.
			listen := func(network, address string) (net.Listener, error) {
				require.Equal(t, "tcp4", network)
				require.Equal(t, "127.0.0.1:43821", address)
				l, err := net.Listen(network, "127.0.0.1:0")
				if err == nil {
					addr = l.Addr().String()
				}
				return l, err
			}
			client := &http.Client{
				Transport: &http.Transport{DisableKeepAlives: true},
				Timeout:   2 * time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}
			callback := func(query string, status int) {
				t.Helper()
				req, err := http.NewRequest("GET", "http://"+addr+"/callback?"+query, nil)
				require.NoError(t, err)
				req.Host = "127.0.0.1:43821"
				resp, err := client.Do(req)
				require.NoError(t, err)
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.Equal(t, status, resp.StatusCode)
				require.NotContains(t, string(body), "secret")
				require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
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
			out := oauthTestOutput(func(s string) {
				output += s
				switch s {
				case "Logged in to Spotify.\n":
					require.FileExists(t, path, "confirmed login before saving credential")
				default:
					raw, ok := strings.CutPrefix(s, "Open this URL to log in to Spotify:\n")
					require.True(t, ok, "expected a login link")
					require.NotEmpty(t, addr, "printed login link before binding")
					require.Empty(t, printedURL, "printed more than one login link")
					printedURL = strings.TrimSuffix(raw, "\n")
					visit(printedURL)
				}
			})
			exchanges := 0
			transport := oauthTestTransport(func(r *http.Request) (*http.Response, error) {
				// Runs inside RoundTrip, so failures are reported with assert.
				exchanges++
				form := oauthTestForm(t, r)
				verifier := form.Get("code_verifier")
				hash := sha256.Sum256([]byte(verifier))
				assert.GreaterOrEqual(t, len(verifier), 43, "PKCE verifier too short")
				assert.LessOrEqual(t, len(verifier), 128, "PKCE verifier too long")
				assert.Equal(t, challenge, base64.RawURLEncoding.EncodeToString(hash[:]),
					"PKCE verifier does not match the challenge")
				assert.NotContains(t, output, verifier, "PKCE verifier exposed in CLI output")
				want := url.Values{
					"client_id":     {"test-app"},
					"grant_type":    {"authorization_code"},
					"code":          {"secret-code"},
					"redirect_uri":  {redirect},
					"code_verifier": {verifier},
				}
				assert.Equal(t, want, form, "incorrect authorization exchange form")
				return oauthTestResponse(200, `{"token_type":"Bearer","access_token":"secret-access","refresh_token":"secret-refresh","expires_in":3600}`), nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := oauthLoginWith(ctx, out, "test-app", listen, transport)
			require.NotContains(t, output, "secret", "secret in CLI output")
			if tc.denied {
				require.Error(t, err, "denied login succeeded")
				require.NotContains(t, err.Error(), "secret")
				require.Zero(t, exchanges, "exchanged a code after denial")
				_, err = os.Stat(path)
				require.ErrorIs(t, err, os.ErrNotExist, "unexpected credential after denial")
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, exchanges)
			require.True(t, strings.HasSuffix(output, "Logged in to Spotify.\n"), "no login confirmation")
			noNetwork := oauthTestTransport(func(*http.Request) (*http.Response, error) {
				assert.Fail(t, "fresh credential triggered network request")
				return nil, nil
			})
			tok, err := oauthTokenWith(ctx, noNetwork)
			require.NoError(t, err, "cached token")
			require.Equal(t, "secret-access", tok)
			for p, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
				info, err := os.Stat(p)
				require.NoError(t, err)
				if runtime.GOOS != "windows" {
					require.Equal(t, mode, info.Mode().Perm(), "mode of %s", p)
				}
			}
		})
	}
}

func TestOAuthLoginUnavailableAndCanceled(t *testing.T) {
	var out bytes.Buffer
	ctx := context.Background()
	require.ErrorContains(t, Login(ctx, &out, " "), "SPOTPLAY_CLIENT_ID")
	busy := func(string, string) (net.Listener, error) { return nil, errors.New("port in use") }
	require.Error(t, oauthLoginWith(ctx, &out, "test-app", busy, nil), "logged in without listener")
	require.Empty(t, out.String(), "printed URL without listener")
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
	require.ErrorContains(t, oauthLoginWith(ctx, w, "test-app", listen, nil), "print login URL")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	err := oauthLoginWith(ctx, oauthTestOutput(func(string) { cancel() }), "test-app", listen, nil)
	require.ErrorIs(t, err, context.Canceled)
	ln, err := net.Listen("tcp4", addr)
	require.NoError(t, err, "listener not released")
	ln.Close()
}

func TestOAuthRefresh(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(fmt.Sprintf("rotate=%t", rotate), func(t *testing.T) {
			path := oauthTestHome(t)
			t.Setenv("SPOTPLAY_CLIENT_ID", "")
			cred := oauthCredential{ClientID: "stored-id", AccessToken: "old", RefreshToken: "original", ExpiresAt: time.Now().Add(10 * time.Second)}
			require.NoError(t, oauthStore(cred))
			before, err := os.Stat(path)
			require.NoError(t, err)
			transport := oauthTestTransport(func(r *http.Request) (*http.Response, error) {
				// Runs inside RoundTrip, so failures are reported with assert.
				want := url.Values{
					"grant_type":    {"refresh_token"},
					"client_id":     {"stored-id"},
					"refresh_token": {"original"},
				}
				assert.Equal(t, want, oauthTestForm(t, r), "invalid refresh request")
				extra := ""
				if rotate {
					extra = `,"refresh_token":"replacement"`
				}
				return oauthTestResponse(200, `{"access_token":"new","token_type":"Bearer","expires_in":3600`+extra+"}"), nil
			})
			tok, err := oauthTokenWith(context.Background(), transport)
			require.NoError(t, err, "refresh")
			require.Equal(t, "new", tok)
			after, err := os.Stat(path)
			require.NoError(t, err)
			assert.False(t, os.SameFile(before, after), "credential rewritten in place")
			got, err := oauthLoad()
			require.NoError(t, err)
			wantRefresh := "original"
			if rotate {
				wantRefresh = "replacement"
			}
			assert.Equal(t, "stored-id", got.ClientID)
			assert.Equal(t, "new", got.AccessToken)
			assert.Equal(t, wantRefresh, got.RefreshToken)
			assert.GreaterOrEqual(t, time.Until(got.ExpiresAt), 59*time.Minute)
			entries, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			require.Len(t, entries, 1, "unexpected files after refresh")
		})
	}
}

func TestOAuthExchangeFailure(t *testing.T) {
	path := oauthTestHome(t)
	cred := oauthCredential{ClientID: "stored", AccessToken: "secret-old", RefreshToken: "secret-refresh", ExpiresAt: time.Now().Add(-time.Hour)}
	require.NoError(t, oauthStore(cred))
	before, err := os.ReadFile(path)
	require.NoError(t, err)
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
				// Runs inside RoundTrip, so failures are reported with assert.
				requests++
				assert.Equal(t, 1, requests, "followed redirect with credentials")
				r.Body.Close()
				resp := oauthTestResponse(tc.status, tc.body)
				resp.Header.Set("Location", "https://example.invalid/secret-location")
				return resp, nil
			}))
			require.Empty(t, tok)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "secret", "token failure not handled privately")
			require.Equal(t, 1, requests)
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, before, after, "failed refresh altered saved credential")
		})
	}
}

func TestOAuthLogout(t *testing.T) {
	path := oauthTestHome(t)
	require.NoError(t, Logout(io.Discard))
	_, err := Token(context.Background())
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Dir(path))
	require.ErrorIs(t, err, os.ErrNotExist, "created directory without credential")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	other := filepath.Join(filepath.Dir(path), "keep")
	for _, p := range []string{path, other} {
		require.NoError(t, os.WriteFile(p, []byte("secret-corrupt"), 0600))
	}
	_, err = Token(context.Background())
	require.Error(t, err, "accepted a corrupt credential")
	require.NotContains(t, err.Error(), "secret", "corrupt credential not handled privately")
	for range 2 {
		require.NoError(t, Logout(io.Discard))
	}
	_, err = os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "credential still exists")
	require.FileExists(t, other, "unrelated file removed")
}

func TestOAuthUnsafeStorage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests POSIX permissions and symlinks")
	}
	path := oauthTestHome(t)
	dir := filepath.Dir(path)
	outside := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0700))
	require.NoError(t, os.Symlink(outside, dir))
	cred := oauthCredential{
		ClientID:     "app",
		AccessToken:  "test-access",
		RefreshToken: "test-refresh",
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	require.Error(t, oauthStore(cred), "stored credential through directory symlink")
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries, "wrote outside config directory")
	require.NoError(t, os.Remove(dir))
	require.NoError(t, oauthStore(cred))
	require.NoError(t, os.Chmod(path, 0644))
	_, err = Token(context.Background())
	require.Error(t, err, "accepted readable-by-others credential")
	require.NoError(t, os.Chmod(path, 0600))
	target := filepath.Join(dir, "other.json")
	require.NoError(t, os.Rename(path, target))
	require.NoError(t, os.Symlink(target, path))
	_, err = Token(context.Background())
	require.Error(t, err, "loaded credential through file symlink")
	require.NoError(t, Logout(io.Discard))
	require.FileExists(t, target, "logout removed symlink target")
}
