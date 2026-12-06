package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"
)

const profileSettings = "auth.json"
const profileMarker = ".spotplay-profile"

var profileGeneration = regexp.MustCompile(`^browser-[0-9a-f]{32}$`)

type profilePreference struct {
	Mode       string `json:"mode"`
	Browser    string `json:"browser,omitempty"`
	Generation string `json:"generation,omitempty"`
}

func (p profilePreference) valid() bool {
	switch p.Mode {
	case "oauth":
		return p.Browser == "" && p.Generation == ""
	case "cookies":
		// Older Chromium settings remain readable for status and safe cleanup.
		return (p.Browser == "chrome" || p.Browser == "chromium") && profileGeneration.MatchString(p.Generation)
	}
	return false
}

// A separate key namespace prevents a browser generation's token from ever
// being mistaken for an explicitly supplied cookie (or another account).
func (p profilePreference) key() string { return "profile:" + p.Browser + ":" + p.Generation }

func profileID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func profilePrivate(info fs.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func profileCheckDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !profilePrivate(info) {
		return errors.New("spotplay requires a private directory, not a symlink (chmod 700)")
	}
	return nil
}

func profileRoot(create bool) (*os.Root, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(base) {
		return nil, errors.New("spotplay config directory must be absolute")
	}
	dir := filepath.Join(base, "spotplay")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	if err := profileCheckDir(dir); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func profileRead(r *os.Root) (profilePreference, error) {
	var p profilePreference
	st, err := r.Lstat(profileSettings)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if !st.Mode().IsRegular() || !profilePrivate(st) {
		return p, errors.New("auth settings must be a private regular file (chmod 600)")
	}
	f, err := r.Open(profileSettings)
	if err != nil {
		return p, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return p, err
	}
	if len(b) > 4096 || json.Unmarshal(b, &p) != nil || !p.valid() {
		return profilePreference{}, errors.New("invalid spotplay auth settings; run 'spotplay auth logout' to reset")
	}
	return p, nil
}

func profileWrite(r *os.Root, p profilePreference) error {
	if !p.valid() {
		return errors.New("invalid spotplay auth preference")
	}
	tmp := ".auth-" + profileID()
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	err = json.NewEncoder(f).Encode(p)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return r.Rename(tmp, profileSettings)
}

// Only recursively remove direct children created as generations. The marker
// also keeps a plausible-looking name alone from conferring ownership.
func profileOwned(r *os.Root, name string) (bool, error) {
	if !profileGeneration.MatchString(name) {
		return false, nil
	}
	st, err := r.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.IsDir() || !profilePrivate(st) {
		return false, nil
	}
	marker := filepath.Join(name, profileMarker)
	st, err = r.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || !profilePrivate(st) || st.Size() != int64(len(name)) {
		return false, nil
	}
	f, err := r.Open(marker)
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(name)+1)))
	return string(data) == name, err
}

func profileRemoveGeneration(r *os.Root, name string) error {
	owned, err := profileOwned(r, name)
	if err != nil || !owned {
		return err
	}
	return r.RemoveAll(name)
}

func profileNew(r *os.Root) (string, error) {
	name := "browser-" + profileID()
	if err := r.Mkdir(name, 0700); err != nil {
		return "", err
	}
	if err := r.WriteFile(filepath.Join(name, profileMarker), []byte(name), 0600); err != nil {
		return "", errors.Join(err, r.RemoveAll(name))
	}
	return name, nil
}

// cachedSession and forgetCookieToken use the shared cache path. Reject a
// redirected app directory or non-file leaf before handing off to either.
func profileCachePath() (string, error) {
	path, err := cookieCachePath()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("spotplay cache directory must be absolute")
	}
	if err := profileCheckDir(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
		return path, nil
	} else if err != nil {
		return "", err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("spotplay session cache is not a regular file")
	}
	return path, nil
}

func profileForgetCache() error {
	if _, err := profileCachePath(); err != nil {
		return err
	}
	return forgetCookieToken()
}

// Called after explicit environment credentials. Only fall through to OAuth
// when configured is false AND err is nil (missing settings or OAuth mode).
func profileCookieToken(ctx context.Context) (string, bool, error) {
	r, err := profileRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer r.Close()
	p, err := profileRead(r)
	if err != nil || p.Mode != "cookies" {
		return "", false, err
	}
	if p.Browser != "chrome" {
		return "", true, fmt.Errorf("legacy Chromium login is not supported: %w", errNoCachedSession)
	}
	owned, err := profileOwned(r, p.Generation)
	if err != nil {
		return "", true, err
	}
	if !owned {
		return "", true, fmt.Errorf("dedicated Chrome profile is missing or unsafe: %w", errNoCachedSession)
	}
	token, err := cachedSession(ctx, p.key())
	return token, true, err
}

func authRun(ctx context.Context, args []string, out io.Writer) error {
	return authRunWith(ctx, args, out, authLogins{
		profile: browserSignIn,
		cookie:  browserSession,
		oauth:   oauthLogin,
	})
}

type profileBrowserSignIn func(context.Context, string, string, io.Writer) (webSession, error)

type authLogins struct {
	profile profileBrowserSignIn
	cookie  func(context.Context, string) (webSession, error)
	oauth   func(context.Context, io.Writer) error
}

func authRunWith(ctx context.Context, args []string, out io.Writer, logins authLogins) error {
	if len(args) == 1 {
		switch args[0] {
		case "help":
			return help(out, "auth")
		case "logout":
			return profileLogout(out)
		case "login":
			args = []string{"--mode=oauth"}
		}
	}
	flags := flag.NewFlagSet("auth", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	mode := flags.String("mode", "cookies", "cookies or oauth")
	browser := flags.String("browser", "chrome", "chrome")
	interactive := flags.Bool("interactive", false, "allow a dedicated Chrome login")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return help(out, "auth")
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: spotplay auth [--mode cookies|oauth] [--browser chrome] [--interactive], " +
			"or spotplay auth status|login|logout")
	}
	if *mode != "cookies" && *mode != "oauth" {
		return errors.New("--mode must be cookies or oauth")
	}
	var cookieFlag string
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "browser" || f.Name == "interactive" {
			cookieFlag = f.Name
		}
	})
	if *mode == "oauth" && cookieFlag != "" {
		return fmt.Errorf("--%s is only available with --mode cookies", cookieFlag)
	}
	if *browser != "chrome" {
		return errors.New("--browser must be chrome")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if *mode == "cookies" {
		if !*interactive {
			return confirmCachedCookie(ctx, out)
		}
		cookie, err := explicitCookie()
		if err != nil {
			return err
		}
		if cookie != "" {
			return loginExplicitCookie(ctx, cookie, out, logins.cookie)
		}
	}
	r, err := profileRoot(true)
	if err != nil {
		return err
	}
	defer r.Close()
	old, err := profileRead(r)
	if err != nil {
		return err
	}
	if *mode == "oauth" {
		if err := logins.oauth(ctx, out); err != nil {
			return err
		}
		if err := profileWrite(r, profilePreference{Mode: "oauth"}); err != nil {
			return err
		}
	} else {
		if err := profileSignIn(ctx, r, *browser, out, logins.profile); err != nil {
			return err
		}
	}
	if old.Mode == "cookies" {
		err := profileRemoveGeneration(r, old.Generation)
		if *mode == "oauth" {
			err = errors.Join(err, profileForgetCache())
		}
		if err != nil {
			return fmt.Errorf("new sign-in is active, but cleaning up the previous sign-in failed: %w", err)
		}
	}
	if *mode == "cookies" {
		_, err = fmt.Fprintln(out, "Signed in to Spotify using a dedicated "+*browser+" profile.")
	}
	return err
}

func confirmCachedCookie(ctx context.Context, out io.Writer) error {
	_, configured, err := cookieToken(ctx)
	if err != nil {
		return err
	}
	if !configured {
		return errNoCachedSession
	}
	_, err = fmt.Fprintln(out, "Using a cached spotplay session (checked offline).")
	return err
}

// An explicitly supplied cookie uses a temporary Chrome profile and never
// replaces the selected login mode or dedicated profile on disk.
func loginExplicitCookie(ctx context.Context, cookie string, out io.Writer,
	mint func(context.Context, string) (webSession, error),
) error {
	key := cookieKey(cookie)
	_, err := cachedSession(ctx, key)
	if errors.Is(err, errNoCachedSession) {
		path, err := profileCachePath()
		if err != nil {
			return err
		}
		s, err := mint(ctx, cookie)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !s.usable(time.Now().Add(time.Minute)) {
			return errors.New("Chrome did not return a usable signed-in Spotify session")
		}
		if err := storeCookieToken(path, cookieCache{Key: key, Session: s}); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Using a cached spotplay session for the supplied cookie.")
	return err
}

func profileSignIn(ctx context.Context, r *os.Root, browser string, out io.Writer, signIn profileBrowserSignIn) (err error) {
	path, err := profileCachePath()
	if err != nil {
		return err
	}
	name, err := profileNew(r)
	if err != nil {
		return err
	}
	// Until the atomic settings rename commits this login, the generation belongs
	// only to this invocation. A failed relogin must leave the old profile usable.
	defer func() {
		if err != nil {
			err = errors.Join(err, r.RemoveAll(name))
		}
	}()
	s, err := signIn(ctx, browser, filepath.Join(r.Name(), name), out)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.usable(time.Now().Add(time.Minute)) {
		return errors.New("browser did not return a signed-in Spotify session")
	}
	p := profilePreference{Mode: "cookies", Browser: browser, Generation: name}
	if err := storeCookieToken(path, cookieCache{Key: p.key(), Session: s}); err != nil {
		return err
	}
	if err := profileWrite(r, p); err != nil {
		return errors.Join(err, profileForgetCache())
	}
	return nil
}

func profileLogout(out io.Writer) error {
	if err := errors.Join(profileClearConfig(), profileForgetCache()); err != nil {
		return err
	}
	_, err := fmt.Fprintln(out, "Signed out locally: removed spotplay's OAuth credential, session cache, dedicated profiles and auth settings. Unset any credential environment variables separately.")
	return err
}

func profileClearConfig() error {
	r, err := profileRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer r.Close()
	// Do not trust (or even parse) settings during logout. This also recovers
	// abandoned generations after an interrupted sign-in without deleting siblings.
	entries, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return err
	}
	var result error
	for _, e := range entries {
		switch e.Name() {
		case "oauth.json", profileSettings:
			if e.IsDir() {
				result = errors.Join(result, errors.New("refusing to remove a directory in place of an auth file"))
				continue
			}
			if e.Name() == "oauth.json" {
				err = oauthLogout()
			} else {
				err = r.Remove(profileSettings)
			}
		default:
			err = profileRemoveGeneration(r, e.Name())
		}
		result = errors.Join(result, err)
	}
	return result
}
