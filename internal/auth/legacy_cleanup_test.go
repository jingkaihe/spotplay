package auth

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

func profileTestDir(t *testing.T) string {
	t.Helper()
	base, err := os.UserConfigDir()
	require.NoError(t, err)
	return filepath.Join(base, "spotplay")
}

func profileTestCacheDir(t *testing.T) string {
	t.Helper()
	base, err := os.UserCacheDir()
	require.NoError(t, err)
	return filepath.Join(base, "spotplay")
}

func profileTestMissing(t *testing.T, path string) {
	t.Helper()
	_, err := os.Lstat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "%s should not exist", path)
}

func profileTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, data, 0600))
}

func profileTestMkdir(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(path, 0700))
}

func profileTestSymlink(t *testing.T, target, path string) {
	t.Helper()
	require.NoError(t, os.Symlink(target, path))
}

func profileTestKept(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "unrelated file %s missing", path)
	require.Equal(t, "keep", string(data), "unrelated file %s changed", path)
}

func TestLogoutEmptyHome(t *testing.T) {
	testutil.Home(t)
	var out bytes.Buffer
	require.NoError(t, Logout(&out))
	require.Contains(t, out.String(), "Signed out locally")
	profileTestMissing(t, profileTestDir(t))
	profileTestMissing(t, profileTestCacheDir(t))
}

func TestLogoutRemovesOnlyOwnedFiles(t *testing.T) {
	testutil.Home(t)
	dir, cache := profileTestDir(t), profileTestCacheDir(t)
	profileTestMkdir(t, dir)
	profileTestMkdir(t, cache)

	settings := filepath.Join(dir, "auth.json")
	oauth := filepath.Join(dir, "oauth.json")
	session := filepath.Join(cache, "session.json")
	for _, path := range []string{settings, oauth, session} {
		profileTestFile(t, path, []byte("invalid JSON"))
	}
	owned := "browser-" + strings.Repeat("a", 32)
	profile := filepath.Join(dir, owned)
	profileTestMkdir(t, profile)
	profileTestFile(t, filepath.Join(profile, profileMarker), []byte(owned))
	profileTestFile(t, filepath.Join(profile, "nested-data"), []byte("old"))

	// Neither a plausible name nor a marker alone confers ownership.
	unmarked := filepath.Join(dir, "browser-"+strings.Repeat("b", 32))
	mismatched := filepath.Join(dir, "browser-"+strings.Repeat("c", 32))
	personal := filepath.Join(dir, "Default")
	cooldown := filepath.Join(cache, "web-api-backoff")
	for _, path := range []string{unmarked, mismatched, personal, cooldown} {
		profileTestMkdir(t, path)
	}
	profileTestFile(t, filepath.Join(mismatched, profileMarker), []byte(owned))
	profileTestFile(t, filepath.Join(personal, profileMarker), []byte("Default"))
	keep := []string{
		filepath.Join(unmarked, "file"),
		filepath.Join(mismatched, "file"),
		filepath.Join(personal, "file"),
		filepath.Join(cooldown, "12345"),
		filepath.Join(dir, "config.yaml"),
	}
	for _, path := range keep {
		profileTestFile(t, path, []byte("keep"))
	}
	for range 2 {
		require.NoError(t, Logout(io.Discard))
	}
	for _, path := range []string{settings, oauth, session, profile} {
		profileTestMissing(t, path)
	}
	for _, path := range keep {
		profileTestKept(t, path)
	}
}

func TestLogoutSkipsNonPrivateProfiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX permissions")
	}
	for _, shared := range []string{".", profileMarker} {
		t.Run(shared, func(t *testing.T) {
			testutil.Home(t)
			name := "browser-" + strings.Repeat("a", 32)
			dir := filepath.Join(profileTestDir(t), name)
			profileTestMkdir(t, dir)
			profileTestFile(t, filepath.Join(dir, profileMarker), []byte(name))
			require.NoError(t, os.Chmod(filepath.Join(dir, shared), 0755))
			file := filepath.Join(dir, "file")
			profileTestFile(t, file, []byte("keep"))
			require.NoError(t, Logout(io.Discard))
			profileTestKept(t, file)
		})
	}
}

func TestLogoutRefusesDirectoryInPlaceOfFile(t *testing.T) {
	testutil.Home(t)
	dir := profileTestDir(t)
	paths := []string{
		filepath.Join(dir, "auth.json"),
		filepath.Join(dir, "oauth.json"),
		filepath.Join(profileTestCacheDir(t), "session.json"),
	}
	for _, path := range paths {
		profileTestMkdir(t, path)
	}
	var out bytes.Buffer
	require.Error(t, Logout(&out), "logout accepted directories in place of files")
	require.Empty(t, out.String(), "reported successful logout")
	for _, path := range paths {
		require.DirExists(t, path)
	}
}

func TestLogoutRejectsRedirectedAppDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires unprivileged symlinks")
	}
	testutil.Home(t)
	outside := t.TempDir()
	for _, dir := range []string{profileTestDir(t), profileTestCacheDir(t)} {
		profileTestMkdir(t, filepath.Dir(dir))
		profileTestSymlink(t, outside, dir)
	}
	for _, name := range []string{"auth.json", "oauth.json", "session.json"} {
		profileTestFile(t, filepath.Join(outside, name), []byte("keep"))
	}
	require.Error(t, Logout(io.Discard), "accepted redirected app directory")
	for _, name := range []string{"auth.json", "oauth.json", "session.json"} {
		profileTestKept(t, filepath.Join(outside, name))
	}
}

func TestLogoutDoesNotFollowSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires unprivileged symlinks")
	}
	testutil.Home(t)
	dir, cache := profileTestDir(t), profileTestCacheDir(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "file")
	profileTestFile(t, target, []byte("keep"))
	profileTestMkdir(t, dir)
	profileTestMkdir(t, cache)
	for _, name := range []string{"auth.json", "oauth.json"} {
		profileTestSymlink(t, target, filepath.Join(dir, name))
	}
	session := filepath.Join(cache, "session.json")
	profileTestSymlink(t, target, session)

	linked := filepath.Join(dir, "browser-"+strings.Repeat("a", 32))
	profileTestFile(t, filepath.Join(outside, profileMarker), []byte(filepath.Base(linked)))
	profileTestSymlink(t, outside, linked)
	forged := filepath.Join(dir, "browser-"+strings.Repeat("b", 32))
	profileTestMkdir(t, forged)
	marker := filepath.Join(dir, "unrelated-marker")
	profileTestFile(t, marker, []byte(filepath.Base(forged)))
	profileTestSymlink(t, marker, filepath.Join(forged, profileMarker))
	owned := filepath.Join(dir, "browser-"+strings.Repeat("c", 32))
	profileTestMkdir(t, owned)
	profileTestFile(t, filepath.Join(owned, profileMarker), []byte(filepath.Base(owned)))
	profileTestSymlink(t, outside, filepath.Join(owned, "outside"))

	require.Error(t, Logout(io.Discard), "accepted symlink in place of session cache")
	for _, path := range []string{owned, filepath.Join(dir, "auth.json"), filepath.Join(dir, "oauth.json")} {
		profileTestMissing(t, path)
	}
	for _, path := range []string{linked, filepath.Join(forged, profileMarker), session} {
		_, err := os.Readlink(path)
		require.NoError(t, err, "unowned symlink not preserved")
	}
	profileTestKept(t, target)
}
