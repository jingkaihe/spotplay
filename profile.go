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
	return profileCookieTokenWith(ctx, browserReuse)
}

func profileCookieTokenWith(ctx context.Context, reuse func(context.Context, string, string) (webSession, error)) (string, bool, error) {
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
	if err := ctx.Err(); err != nil {
		return "", true, err
	}
	owned, err := profileOwned(r, p.Generation)
	if err != nil {
		return "", true, err
	}
	if !owned {
		return "", true, errors.New("dedicated browser profile is missing or unsafe; run 'spotplay auth' to sign in again")
	}
	if _, err := profileCachePath(); err != nil {
		return "", true, err
	}
	token, err := cachedSession(ctx, p.key(), func(ctx context.Context) (webSession, error) {
		return reuse(ctx, p.Browser, filepath.Join(r.Name(), p.Generation))
	})
	return token, true, err
}

func authRun(ctx context.Context, args []string, out io.Writer) error {
	return authRunWith(ctx, args, out, browserSignIn, oauthLogin)
}

type profileBrowserSignIn func(context.Context, string, string, io.Writer) (webSession, error)

func authRunWith(ctx context.Context, args []string, out io.Writer, signIn profileBrowserSignIn, login func(context.Context, io.Writer) error) error {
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
	browser := flags.String("browser", "chrome", "chrome or chromium")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return help(out, "auth")
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: spotplay auth [--mode cookies|oauth] [--browser chrome|chromium], or spotplay auth login|logout")
	}
	if *mode != "cookies" && *mode != "oauth" {
		return errors.New("--mode must be cookies or oauth")
	}
	var browserSet bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "browser" {
			browserSet = true
		}
	})
	if *mode == "oauth" && browserSet {
		return errors.New("--browser is only available with --mode cookies")
	}
	if *browser != "chrome" && *browser != "chromium" {
		return errors.New("--browser must be chrome or chromium")
	}
	if err := ctx.Err(); err != nil {
		return err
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
		if err := login(ctx, out); err != nil {
			return err
		}
		if err := profileWrite(r, profilePreference{Mode: "oauth"}); err != nil {
			return err
		}
	} else {
		if err := profileSignIn(ctx, r, *browser, out, signIn); err != nil {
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
	if !s.usable(time.Now()) {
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
