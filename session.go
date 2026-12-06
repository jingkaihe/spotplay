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
func storeCookieToken(path string, c cookieCache) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return errors.New("session cache requires a private directory")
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
	if cookie == "" || len(cookie) > 4096 || strings.HasPrefix(cookie, "sp_dc=") || (&http.Cookie{Name: "sp_dc", Value: cookie}).Valid() != nil || strings.ContainsAny(cookie, " ,") {
		return "", errors.New("expected the sp_dc cookie value only, not a Cookie header")
	}
	sum := sha256.Sum256([]byte(cookie))
	key := hex.EncodeToString(sum[:])
	return cachedSession(ctx, key, func(ctx context.Context) (webSession, error) { return mint(ctx, cookie) })
}

func cachedSession(ctx context.Context, key string, mint func(context.Context) (webSession, error)) (string, error) {
	path, _ := cookieCachePath()
	if path != "" {
		if b, err := readPrivate(path, 32<<10); err == nil {
			var c cookieCache
			if json.Unmarshal(b, &c) == nil && c.Key == key && c.Session.usable(time.Now().Add(time.Minute)) {
				return c.Session.Token, nil
			}
		}
	}
	s, err := mint(ctx)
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
	if t, configured, err := profileCookieToken(ctx); configured || err != nil {
		return t, err
	}
	t, err := oauthToken(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("not signed in: run 'spotplay auth' (cookies) or 'spotplay auth --mode oauth'; see 'spotplay help auth'")
	}
	return t, err
}
