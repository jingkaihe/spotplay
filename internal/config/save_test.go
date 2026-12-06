package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"spotplay/internal/testutil"
)

func TestSaveNewConfig(t *testing.T) {
	testutil.Home(t)
	t.Setenv("SPOTPLAY_WAIT", "true")
	s, err := loadArgs(t, "--transport=web")
	require.NoError(t, err)
	require.NoError(t, SaveClientID(s.Path, "prompted"))
	data, err := os.ReadFile(s.Path)
	require.NoError(t, err)
	var saved map[string]any
	require.NoError(t, toml.Unmarshal(data, &saved))
	require.Equal(t, map[string]any{"client-id": "prompted"}, saved)
	if runtime.GOOS != "windows" {
		checkMode(t, s.Path, 0600)
		checkMode(t, filepath.Dir(s.Path), 0700)
	}
}

func checkMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, want, info.Mode().Perm(), "mode of %s", path)
}

func TestSavePrependsTOML(t *testing.T) {
	testutil.Home(t)
	const body = "# above the table\r\n[table]\r\n# below the table\r\nclient-id  =  'nested'"
	const id = "fixture with ' and \" quotes"
	for _, bom := range []string{"", utf8BOM} {
		path := filepath.Join(t.TempDir(), "settings.toml")
		writeFixture(t, path, bom+body)
		s, err := loadArgs(t, "--config", path)
		require.NoError(t, err, "BOM %q", bom)
		require.Empty(t, s.ClientID, "read the nested client-id, BOM %q", bom)
		require.NoError(t, SaveClientID(s.Path, id), "BOM %q", bom)
		entry, err := toml.Marshal(map[string]string{"client-id": id})
		require.NoError(t, err)
		checkFile(t, path, bom+string(entry)+body)
		s, err = loadArgs(t, "--config", path)
		require.NoError(t, err, "BOM %q", bom)
		require.Equal(t, id, s.ClientID, "BOM %q", bom)
	}
}

func TestSaveReplacesExistingID(t *testing.T) {
	testutil.Home(t)
	for _, tc := range []struct {
		file, data string
		decode     func([]byte, any) error
	}{
		{"settings.toml", "CLIENT-ID = 'old'\n[extra]\nMixedCase = true\n", toml.Unmarshal},
		{"settings.yml", "client-id: old\nextra:\n  MixedCase: true\n", yaml.Unmarshal},
	} {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			writeFixture(t, path, tc.data)
			if runtime.GOOS != "windows" {
				require.NoError(t, os.Chmod(path, 0640))
			}
			require.NoError(t, SaveClientID(path, "new"))
			if runtime.GOOS != "windows" {
				checkMode(t, path, 0640)
			}
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var got map[string]any
			require.NoError(t, tc.decode(data, &got))
			want := map[string]any{"client-id": "new", "extra": map[string]any{"MixedCase": true}}
			require.Equal(t, want, got)
		})
	}
}

func TestSaveLegacyYAML(t *testing.T) {
	testutil.Home(t)
	base, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(base, "spotplay", "config.yaml")
	writeFixture(t, path, "json: true\n")
	s, err := loadArgs(t)
	require.NoError(t, err)
	require.NoError(t, SaveClientID(s.Path, "prompted"))
	s, err = loadArgs(t)
	require.NoError(t, err)
	require.Equal(t, path, s.Path)
	require.True(t, s.JSON, "save dropped the legacy json setting")
	require.Equal(t, "prompted", s.ClientID)
}

func TestSaveRejectsInvalidFilesWithoutChanges(t *testing.T) {
	testutil.Home(t)
	for _, tc := range []struct{ name, data string }{
		{"bad.toml", "client-id: private-fixture\n"},
		{"bad-utf8.toml", "# private-fixture\xff\n"},
		{"bad.yaml", "[private-fixture: \n"},
		{"multi.yml", "first: document\n---\nsecond: private-fixture\n"},
		{"list.yaml", "- private-fixture\n"},
		{"unknown.json", "{}"},
	} {
		path := filepath.Join(t.TempDir(), tc.name)
		writeFixture(t, path, tc.data)
		err := SaveClientID(path, "new")
		require.Error(t, err, tc.name)
		require.NotContains(t, err.Error(), "private-fixture", tc.name)
		checkFile(t, path, tc.data)
	}
}

func TestSaveRejectsNonRegularFiles(t *testing.T) {
	testutil.Home(t)
	dir := filepath.Join(t.TempDir(), "dir.toml")
	require.NoError(t, os.Mkdir(dir, 0700))
	require.Error(t, SaveClientID(dir, "new"), "accepted directory")
	path := filepath.Join(dir, "settings.toml")
	link := filepath.Join(dir, "link.toml")
	const original = "client-id = 'original'\n"
	writeFixture(t, path, original)
	err := os.Symlink(path, link)
	if err != nil && runtime.GOOS == "windows" {
		t.Skipf("cannot create test symlink: %v", err)
	}
	require.NoError(t, err)
	require.Error(t, SaveClientID(link, "new"), "accepted symlink")
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, path, target, "changed symlink")
	checkFile(t, path, original)
}
