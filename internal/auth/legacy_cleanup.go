package auth

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
)

const profileMarker = ".spotplay-profile"

var profileGeneration = regexp.MustCompile(`^browser-[0-9a-f]{32}$`)

func profilePrivate(info fs.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func profileOpenRoot(userDir func() (string, error)) (*os.Root, error) {
	base, err := userDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(base) {
		return nil, errors.New("spotplay directory must be absolute")
	}
	dir := filepath.Join(base, "spotplay")
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !profilePrivate(info) {
		return nil, errors.New("spotplay requires a private directory, not a symlink (chmod 700)")
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	// OpenRoot follows symlinks. Pin the same directory we just checked.
	opened, err := r.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		r.Close()
		return nil, errors.New("spotplay directory changed during logout")
	}
	return r, nil
}

// Logout removes local OAuth credentials and app-owned data from older releases.
func Logout(out io.Writer) error {
	if err := errors.Join(profileClearConfig(), profileForgetCache()); err != nil {
		return err
	}
	_, err := fmt.Fprintln(out, "Signed out locally.")
	return err
}

func profileClearConfig() error {
	r, err := profileOpenRoot(os.UserConfigDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer r.Close()

	// Ignore settings contents: even corrupt settings cannot redirect cleanup
	// or hide a marked profile abandoned during sign-in.
	entries, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return err
	}
	var result error
	for _, entry := range entries {
		name := entry.Name()
		switch name {
		case "oauth.json", "auth.json", "sp_dc.json":
			// Both removals unlink a leaf symlink, never its target.
			if !entry.Type().IsRegular() && entry.Type()&fs.ModeSymlink == 0 {
				err = fmt.Errorf("refusing to remove non-file %s", name)
			} else {
				err = r.Remove(name)
			}
		default:
			if !entry.IsDir() || !profileGeneration.MatchString(name) {
				continue
			}
			err = profileRemoveGeneration(r, name)
		}
		result = errors.Join(result, err)
	}
	return result
}

// A generation name alone is not proof of ownership. Old spotplay versions
// wrote the exact directory name into a private marker inside the profile.
func profileRemoveGeneration(r *os.Root, name string) error {
	st, err := r.Lstat(name)
	if err != nil {
		return err
	}
	if !st.IsDir() || !profilePrivate(st) {
		return nil
	}
	marker := filepath.Join(name, profileMarker)
	st, err = r.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || !profilePrivate(st) || st.Size() != int64(len(name)) {
		return nil
	}
	f, err := r.Open(marker)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(name)+1)))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if string(data) != name {
		return nil
	}
	return r.RemoveAll(name)
}

func profileForgetCache() error {
	r, err := profileOpenRoot(os.UserCacheDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer r.Close()

	const name = "session.json"
	st, err := r.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("spotplay session cache is not a regular file")
	}
	return r.Remove(name)
}
