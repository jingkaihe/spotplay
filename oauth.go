package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	oauthAddr         = "127.0.0.1:43821"
	oauthRedirectURI  = "http://" + oauthAddr + "/callback"
	oauthAuthorizeURL = "https://accounts.spotify.com/authorize"
	oauthTokenURL     = "https://accounts.spotify.com/api/token"
	oauthScopes       = "user-read-playback-state user-modify-playback-state user-read-currently-playing " +
		"user-library-read user-library-modify user-follow-read user-follow-modify " +
		"playlist-read-private playlist-read-collaborative playlist-modify-public playlist-modify-private"
	oauthMaxJSON = 64 << 10
)

type oauthCredential struct {
	ClientID     string    `json:"client_id"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func oauthRandom() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func oauthLogin(ctx context.Context, out io.Writer) error {
	return oauthLoginWith(ctx, out, net.Listen, nil, nil)
}

func oauthLoginWith(
	ctx context.Context, out io.Writer, listen func(string, string) (net.Listener, error),
	transport http.RoundTripper, openURL func(string) error,
) error {
	clientID := strings.TrimSpace(os.Getenv("SPOTPLAY_CLIENT_ID"))
	if clientID == "" {
		return errors.New("Spotify OAuth: set SPOTPLAY_CLIENT_ID before logging in")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}

	state, verifier := oauthRandom(), oauthRandom()
	digest := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {oauthRedirectURI},
		"scope":                 {oauthScopes},
		"state":                 {state},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
	}
	ln, err := listen("tcp4", oauthAddr)
	if err != nil {
		return fmt.Errorf("Spotify OAuth: cannot listen on %s: %w", oauthAddr, err)
	}
	code, err := oauthWaitForCode(ctx, ln, out, oauthAuthorizeURL+"?"+query.Encode(), state, openURL)
	if err != nil {
		return err
	}
	cred, err := oauthExchange(ctx, transport, oauthCredential{ClientID: clientID}, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {oauthRedirectURI},
	})
	if err != nil {
		return err
	}
	if err := oauthStore(cred); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "Logged in to Spotify."); err != nil {
		return errors.New("Spotify OAuth: credential saved but could not print confirmation")
	}
	return nil
}

func oauthWaitForCode(
	ctx context.Context, ln net.Listener, out io.Writer, loginURL, state string, openURL func(string) error,
) (string, error) {
	// Bad requests (including a forged denial) must not consume the real callback.
	result := make(chan string, 1)
	var once sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Host != oauthAddr || r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid OAuth callback", http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if q.Has("error") || len(q["code"]) != 1 || code == "" {
			code = ""
			http.Error(w, "Authorization was not completed. Return to spotplay.", http.StatusBadRequest)
		} else {
			io.WriteString(w, "Callback received. Return to spotplay.\n")
		}
		once.Do(func() { result <- code })
	})
	server := &http.Server{
		Handler:        handler,
		ReadTimeout:    5 * time.Second,
		WriteTimeout:   5 * time.Second,
		IdleTimeout:    5 * time.Second,
		MaxHeaderBytes: 16 << 10,
		ErrorLog:       log.New(io.Discard, "", 0),
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = server.Serve(ln) }()
	defer func() {
		// Let the browser receive the response before closing active sockets.
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
		_ = server.Close()
		<-stopped
	}()
	if _, err := fmt.Fprintf(out, "Open this URL to log in to Spotify:\n%s\n", loginURL); err != nil {
		return "", errors.New("Spotify OAuth: could not print login URL")
	}
	if openURL != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := openURL(loginURL); err != nil {
			// A launch error may contain arguments. Keep the URL usable without echoing the error.
			if _, err := fmt.Fprintln(out, "Could not open Google Chrome. Open the URL above manually."); err != nil {
				return "", errors.New("Spotify OAuth: could not print manual login instructions")
			}
		}
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-stopped:
		return "", errors.New("Spotify OAuth: callback listener stopped")
	case code := <-result:
		if code == "" {
			return "", errors.New("Spotify OAuth: authorization was not completed")
		}
		return code, nil
	}
}

func oauthToken(ctx context.Context) (string, error) { return oauthTokenWith(ctx, nil) }

func oauthTokenWith(ctx context.Context, transport http.RoundTripper) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cred, err := oauthLoad()
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("Spotify OAuth: no stored credential; log in first: %w", os.ErrNotExist)
	}
	if err != nil {
		return "", err
	}
	if time.Until(cred.ExpiresAt) > time.Minute {
		return cred.AccessToken, nil
	}
	cred, err = oauthExchange(ctx, transport, cred, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {cred.RefreshToken}})
	if err != nil {
		return "", err
	}
	if err := oauthStore(cred); err != nil {
		return "", err
	}
	return cred.AccessToken, nil
}

func oauthExchange(ctx context.Context, transport http.RoundTripper, cred oauthCredential, form url.Values) (oauthCredential, error) {
	form.Set("client_id", cred.ClientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthCredential{}, errors.New("Spotify OAuth: could not build token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		// In particular, 307 and 308 would replay the secret-bearing POST body.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return oauthCredential{}, ctx.Err()
		}
		return oauthCredential{}, errors.New("Spotify OAuth: could not reach token endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oauthCredential{}, fmt.Errorf("Spotify OAuth: token endpoint returned HTTP %d", resp.StatusCode)
	}
	var token struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Expires int64  `json:"expires_in"`
	}
	const maxExpirySeconds = (1<<63 - 1) / int64(time.Second)
	if !oauthReadJSON(resp.Body, &token) || !strings.EqualFold(token.Type, "Bearer") ||
		token.Access == "" || token.Expires <= 0 || token.Expires > maxExpirySeconds {
		return oauthCredential{}, errors.New("Spotify OAuth: invalid token response")
	}
	cred.AccessToken = token.Access
	cred.ExpiresAt = time.Now().UTC().Add(time.Duration(token.Expires) * time.Second)
	// Spotify may omit the refresh token when the old one is still valid.
	if token.Refresh != "" {
		cred.RefreshToken = token.Refresh
	}
	if cred.RefreshToken == "" {
		return oauthCredential{}, errors.New("Spotify OAuth: missing refresh token")
	}
	return cred, nil
}

func oauthReadJSON(r io.Reader, dst any) bool {
	data, err := io.ReadAll(io.LimitReader(r, oauthMaxJSON+1))
	return err == nil && len(data) <= oauthMaxJSON && json.Unmarshal(data, dst) == nil
}

func oauthPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "spotplay", "oauth.json"), nil
}

func oauthCheckDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("Spotify OAuth: config path is not a directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0 {
		return errors.New("Spotify OAuth: config directory is writable by other users")
	}
	return nil
}

func oauthLoad() (oauthCredential, error) {
	var cred oauthCredential
	path, err := oauthPath()
	if err != nil {
		return cred, err
	}
	if err := oauthCheckDir(filepath.Dir(path)); err != nil {
		return cred, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return cred, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return cred, errors.New("Spotify OAuth: credential must be a private regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return cred, err
	}
	defer f.Close()
	if !oauthReadJSON(f, &cred) || cred.AccessToken == "" || cred.ClientID == "" || cred.RefreshToken == "" || cred.ExpiresAt.IsZero() {
		return oauthCredential{}, errors.New("Spotify OAuth: invalid stored credential; log in again")
	}
	return cred, nil
}

func oauthStore(cred oauthCredential) error {
	data, err := json.Marshal(cred)
	if err != nil || len(data) > oauthMaxJSON {
		return errors.New("Spotify OAuth: cannot encode credential for storage")
	}
	path, err := oauthPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := oauthCheckDir(dir); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	// CreateTemp opens a new 0600 file in the same directory as the destination.
	f, err := os.CreateTemp(dir, ".oauth-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func oauthLogout() error {
	path, err := oauthPath()
	if err != nil {
		return err
	}
	err = oauthCheckDir(filepath.Dir(path))
	if err == nil {
		err = os.Remove(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
