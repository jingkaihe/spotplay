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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type cookieCache struct {
	Key     string
	Session webSession
}

// Old installations can keep using a matching token until it expires.
// Cookie sessions are read-only: new logins use OAuth.
type webSession struct {
	Token     string `json:"accessToken"`
	Expiry    int64  `json:"accessTokenExpirationTimestampMs"`
	Anonymous *bool  `json:"isAnonymous"`
}

func (s webSession) usable(at time.Time) bool {
	return s.Token != "" && s.Expiry > at.UnixMilli() && s.Anonymous != nil && !*s.Anonymous
}

var errNoCachedSession = errors.New("no usable cached spotplay session; " +
	"for a fresh login use 'spotplay auth --mode oauth' (see 'spotplay help auth')")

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
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("credential file must be a regular file")
	}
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

func validCookieValue(cookie string) bool {
	if cookie == "" || len(cookie) > 4096 {
		return false
	}
	if strings.HasPrefix(cookie, "sp_dc=") || strings.ContainsAny(cookie, " ,") {
		return false
	}
	c := http.Cookie{Name: "sp_dc", Value: cookie}
	return c.Valid() == nil
}

// Leave time for the caller to actually use the token before it expires.
func (s webSession) cacheable() bool {
	return s.usable(time.Now().Add(time.Minute))
}

func cookieKey(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

// The cache is the only cookie token source during ordinary command execution.
func cachedSession(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := profileCachePath()
	if err != nil {
		return "", err
	}
	return readCachedSession(path, key)
}

func readCachedSession(path, key string) (string, error) {
	b, err := readPrivate(path, 32<<10)
	if errors.Is(err, os.ErrNotExist) {
		return "", errNoCachedSession
	}
	if err != nil {
		return "", err
	}
	var c cookieCache
	if json.Unmarshal(b, &c) != nil || c.Key != key || !c.Session.cacheable() {
		return "", errNoCachedSession
	}
	return c.Session.Token, nil
}

func explicitCookie() (string, error) {
	c, file := os.Getenv("SPOTPLAY_SP_DC"), os.Getenv("SPOTPLAY_COOKIE_FILE")
	if c == "" && file == "" {
		return "", nil
	}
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
	if !validCookieValue(c) {
		return "", errors.New("expected the sp_dc cookie value only, not a Cookie header")
	}
	return c, nil
}

func cookieToken(ctx context.Context) (string, bool, error) {
	cookie, err := explicitCookie()
	if err != nil {
		return "", true, err
	}
	if cookie != "" {
		token, err := cachedSession(ctx, cookieKey(cookie))
		return token, true, err
	}
	return profileCookieToken(ctx)
}

func accessToken(ctx context.Context) (string, error) {
	if t := os.Getenv("SPOTPLAY_ACCESS_TOKEN"); t != "" {
		return t, nil
	}
	if t, configured, err := cookieToken(ctx); configured || err != nil {
		return t, err
	}
	t, err := oauthToken(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("not signed in: %w", errNoCachedSession)
	}
	return t, err
}
