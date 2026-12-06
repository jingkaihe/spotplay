// Package auth: sp_dc cookie authentication against the Spotify web player.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	spdcOrigin       = "https://open.spotify.com"
	spdcTokenURL     = spdcOrigin + "/api/token"
	spdcTimeURL      = spdcOrigin + "/api/server-time"
	spdcUserAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	spdcMaxJSON      = 64 << 10
	spdcBundleMax    = 8 << 20
	spdcHTTPTimeout  = 20 * time.Second
	spdcExpiryMargin = time.Minute
)

// spdcFallbackSecret is the obfuscated TOTP secret for protocol version 61,
// extracted from the web player bundle. Newer versions are discovered at
// runtime by reading the live bundle; this keeps login working offline.
const spdcFallbackVersion = 61
const spdcFallbackSecret = ",7/*F(\"rLJ2oxaKL^f+E1xvP@N"

type spdcCredential struct {
	SPDC        string    `json:"sp_dc"`
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type spdcBundleSecret struct {
	Secret  string `json:"secret"`
	Version int    `json:"version"`
}

// spdcSecretCache holds the discovered bundle secrets for the process lifetime.
var (
	spdcSecretsOnce sync.Once
	spdcSecrets     []spdcBundleSecret
	spdcSecretsErr  error
)

// The secret is quoted with either single or double quotes; RE2 has no
// backreferences, so accept both and trim the delimiters in post-processing.
var spdcSecretRe = regexp.MustCompile(`\{secret:('([^']+)'|"([^"]+)"),\s*version:(\d+)\}`)
var spdcBundleRe = regexp.MustCompile(`https://open\.spotifycdn\.com/cdn/build/web-player/[A-Za-z0-9_.\-]+\.js`)

// spdcDeriveKey turns a bundle secret into the HMAC key: the decimal string of
// code XOR (index%33+9) per character.
func spdcDeriveKey(secret string) []byte {
	var b strings.Builder
	for i, c := range []byte(secret) {
		b.WriteString(strconv.Itoa(int(c) ^ (i%33 + 9)))
	}
	return []byte(b.String())
}

// spdcTOTP returns the 6-digit time-based code for a millisecond timestamp.
func spdcTOTP(key []byte, ms int64) string {
	counter := uint64(ms / 1000 / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 0x0F
	code := binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7FFFFFFF
	return fmt.Sprintf("%06d", code%1000000)
}

// spdcServerTime fetches Spotify's clock in milliseconds; falls back to local time.
func spdcServerTime(ctx context.Context, client *http.Client) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spdcTimeURL, nil)
	if err != nil {
		return time.Now().UnixMilli()
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", spdcUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return time.Now().UnixMilli()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return time.Now().UnixMilli()
	}
	var payload struct {
		ServerTime int64 `json:"serverTime"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, spdcMaxJSON))
	if err != nil || json.Unmarshal(body, &payload) != nil || payload.ServerTime < 1e12 {
		return time.Now().UnixMilli()
	}
	return payload.ServerTime * 1000
}

// spdcDiscoverSecrets reads the live web-player bundle for TOTP secrets.
// The highest version wins; the hardcoded v61 fallback always applies.
func spdcDiscoverSecrets(ctx context.Context, client *http.Client) []spdcBundleSecret {
	spdcSecretsOnce.Do(func() {
		found := map[int]string{}
		page, err := spdcFetch(ctx, client, spdcOrigin+"/", "text/html")
		if err == nil {
			for _, u := range spdcBundleRe.FindAllString(string(page), -1) {
				if body, err := spdcFetch(ctx, client, u, "*/*"); err == nil {
					spdcParseSecrets(string(body), found)
				}
			}
		}
		secrets := make([]spdcBundleSecret, 0, len(found)+1)
		for v, s := range found {
			if v > 0 && s != "" {
				secrets = append(secrets, spdcBundleSecret{Secret: s, Version: v})
			}
		}
		// The fallback always participates; runtime discoveries replace it.
		secrets = append(secrets, spdcBundleSecret{Secret: spdcFallbackSecret, Version: spdcFallbackVersion})
		spdcSecrets = secrets
	})
	return spdcSecrets
}

func spdcParseSecrets(body string, found map[int]string) {
	for _, m := range spdcSecretRe.FindAllStringSubmatch(body, -1) {
		v, err := strconv.Atoi(m[4])
		if err != nil {
			continue
		}
		raw := m[2]
		if raw == "" {
			raw = m[3]
		}
		raw = strings.ReplaceAll(raw, `\\`, `\`)
		raw = strings.ReplaceAll(raw, `\'`, `'`)
		if raw != "" {
			found[v] = raw
		}
	}
}

func spdcFetch(ctx context.Context, client *http.Client, url, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", spdcUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, spdcBundleMax))
}

// spdcActiveSecret returns the highest-version secret available.
func spdcActiveSecret(secrets []spdcBundleSecret) spdcBundleSecret {
	best := secrets[0]
	for _, s := range secrets[1:] {
		if s.Version > best.Version {
			best = s
		}
	}
	return best
}

// spdcExchange trades the sp_dc cookie for a user access token.
func spdcExchange(ctx context.Context, client *http.Client, spdc string, transport http.RoundTripper) (spdcCredential, error) {
	if transport != nil {
		client.Transport = transport
	}
	secrets := spdcDiscoverSecrets(ctx, client)
	active := spdcActiveSecret(secrets)
	now := spdcServerTime(ctx, client)
	code := spdcTOTP(spdcDeriveKey(active.Secret), now)
	q := url.Values{
		"reason":      {"init"},
		"productType": {"web-player"},
		"totp":        {code},
		"totpServer":  {code},
		"totpVer":     {strconv.Itoa(active.Version)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spdcTokenURL+"?"+q.Encode(), nil)
	if err != nil {
		return spdcCredential{}, errors.New("Spotify sp_dc: could not build the token request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", spdcUserAgent)
	req.Header.Set("Cookie", "sp_dc="+spdc)
	req.Header.Set("Referer", spdcOrigin+"/")
	req.Header.Set("Origin", spdcOrigin)
	req.Header.Set("app-platform", "WebPlayer")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return spdcCredential{}, ctx.Err()
		}
		return spdcCredential{}, errors.New("Spotify sp_dc: could not reach the token endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return spdcCredential{}, errors.New("Spotify sp_dc: the cookie was rejected; sign in to open.spotify.com and run 'spotplay auth login' again")
	}
	if resp.StatusCode != http.StatusOK {
		return spdcCredential{}, fmt.Errorf("Spotify sp_dc: token endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, spdcMaxJSON))
	if err != nil {
		return spdcCredential{}, errors.New("Spotify sp_dc: unreadable token response")
	}
	var payload struct {
		AccessToken string `json:"accessToken"`
		ExpiryMs    int64  `json:"accessTokenExpirationTimestampMs"`
		Anonymous   *bool  `json:"isAnonymous"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.AccessToken == "" {
		return spdcCredential{}, errors.New("Spotify sp_dc: invalid token response")
	}
	if payload.Anonymous != nil && *payload.Anonymous {
		return spdcCredential{}, errors.New("Spotify sp_dc: cookie expired; sign in to open.spotify.com and run 'spotplay auth login' again")
	}
	if payload.ExpiryMs < time.Now().UnixMilli() {
		return spdcCredential{}, errors.New("Spotify sp_dc: token already expired")
	}
	expires := time.UnixMilli(payload.ExpiryMs).UTC()
	return spdcCredential{SPDC: spdc, AccessToken: payload.AccessToken, ExpiresAt: expires}, nil
}

// SPDCPath returns the file where SPDCLogin saves the cookie.
func SPDCPath() (string, error) {
	return spdcPath()
}

func spdcPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "spotplay", "sp_dc.json"), nil
}

// spdcValidCookie rejects Cookie-header pastes and overlong values.
func spdcValidCookie(v string) bool {
	if v == "" || len(v) > 4096 {
		return false
	}
	if strings.HasPrefix(v, "sp_dc=") || strings.ContainsAny(v, ";, \t\r\n") {
		return false
	}
	return strings.Trim(v, " ") == v
}

// SPDCLogin stores an sp_dc cookie after verifying it produces a user token.
func SPDCLogin(ctx context.Context, out io.Writer, cookie string) error {
	cookie = strings.TrimSpace(cookie)
	if !spdcValidCookie(cookie) {
		return errors.New("Spotify sp_dc: paste the cookie value only, not a full Cookie header")
	}
	client := &http.Client{Timeout: spdcHTTPTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if hook := SPDCLoginTransport; hook != nil {
		client.Transport = hook
	}
	cred, err := spdcExchange(ctx, client, cookie, nil)
	if err != nil {
		return err
	}
	if err := spdcStore(cred); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "Logged in to Spotify with sp_dc."); err != nil {
		return errors.New("Spotify sp_dc: credential saved but could not print confirmation")
	}
	return nil
}

// SPDCLoginTransport lets tests substitute the login transport; nil in production.
var SPDCLoginTransport http.RoundTripper

// spdcToken returns a fresh access token for the stored sp_dc credential.
func spdcToken(ctx context.Context, transport http.RoundTripper) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cred, err := spdcLoad()
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("not signed in; run 'spotplay auth': %w", os.ErrNotExist)
	}
	if err != nil {
		return "", err
	}
	if time.Until(cred.ExpiresAt) > spdcExpiryMargin {
		return cred.AccessToken, nil
	}
	client := &http.Client{Timeout: spdcHTTPTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cred, err = spdcExchange(ctx, client, cred.SPDC, transport)
	if err != nil {
		return "", err
	}
	if err := spdcStore(cred); err != nil {
		return "", err
	}
	return cred.AccessToken, nil
}

func spdcStore(cred spdcCredential) error {
	data, err := json.Marshal(cred)
	if err != nil || len(data) > spdcMaxJSON {
		return errors.New("Spotify sp_dc: cannot encode credential for storage")
	}
	path, err := spdcPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := checkConfigDir(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".sp_dc-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0600); err != nil {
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

// Logout deletes the saved sp_dc credential.
func Logout(out io.Writer) error {
	path, err := spdcPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = fmt.Fprintln(out, "Signed out locally.")
	return err
}

func checkConfigDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("Spotify sp_dc: config path is not a directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0022 != 0 {
		return errors.New("Spotify sp_dc: config directory is writable by other users")
	}
	return nil
}

func spdcLoad() (spdcCredential, error) {
	var cred spdcCredential
	path, err := spdcPath()
	if err != nil {
		return cred, err
	}
	if err := checkConfigDir(filepath.Dir(path)); err != nil {
		return cred, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return cred, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return cred, errors.New("Spotify sp_dc: credential must be a private regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return cred, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, spdcMaxJSON))
	if err != nil || json.Unmarshal(body, &cred) != nil || cred.SPDC == "" || cred.AccessToken == "" || cred.ExpiresAt.IsZero() {
		return spdcCredential{}, errors.New("Spotify sp_dc: invalid stored credential; log in again")
	}
	return cred, nil
}

func spdcConfigured() bool {
	_, err := spdcLoad()
	return err == nil
}

// SPDCCookie returns the stored cookie for status display (never the token).
func spdcSecretPreview() string {
	cred, err := spdcLoad()
	if err != nil || len(cred.SPDC) < 8 {
		return ""
	}
	sum := sha1.Sum([]byte(cred.SPDC))
	return hex.EncodeToString(sum[:4])
}

// Token returns the web-player access token for the saved sp_dc credential,
// refreshing it when it is about to expire.
func Token(ctx context.Context) (string, error) {
	return spdcToken(ctx, nil)
}

// SPDCConfigured reports whether an sp_dc credential is stored and readable.
func SPDCConfigured() bool {
	_, err := spdcLoad()
	return err == nil
}

// SPDCCookieSource describes where a login cookie may come from.
func SPDCCookie() (string, error) {
	if v := strings.TrimSpace(os.Getenv("SPOTPLAY_SP_DC")); v != "" {
		return v, nil
	}
	if path := os.Getenv("SPOTPLAY_COOKIE_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading SPOTPLAY_COOKIE_FILE: %w", err)
		}
		v := strings.TrimSpace(string(data))
		if v == "" {
			return "", errors.New("SPOTPLAY_COOKIE_FILE is empty")
		}
		return v, nil
	}
	return "", nil
}
