package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	"spotplay/internal/testutil"
)

func loadArgs(t *testing.T, args ...string) (Settings, error) {
	t.Helper()
	fs := pflag.NewFlagSet("spotplay", pflag.ContinueOnError)
	Register(fs)
	require.NoError(t, fs.Parse(args))
	return Load(fs)
}

func writeFixture(t *testing.T, path, data string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(got), "contents of %s", path)
}

func TestPrecedence(t *testing.T) {
	testutil.Home(t)
	check := func(want Settings, args ...string) {
		t.Helper()
		got, err := loadArgs(t, args...)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "spotplay", "config.toml")
	check(Settings{Path: path, Theme: "auto", ImageProtocol: "auto"})
	_, err := os.Stat(filepath.Dir(path))
	require.ErrorIs(t, err, os.ErrNotExist, "Load created a settings directory")
	const data = "json = true\nwait = false\n"
	writeFixture(t, path, data)
	check(Settings{Path: path, Theme: "auto", ImageProtocol: "auto", JSON: true})
	t.Setenv("SPOTPLAY_WAIT", "true")
	check(Settings{Path: path, Theme: "auto", ImageProtocol: "auto", JSON: true, Wait: true})
	check(Settings{Path: path, Theme: "auto", ImageProtocol: "auto", Wait: true}, "--json=false")
	checkFile(t, path, data)

	writeFixture(t, path, "json: true\n")
	_, err = loadArgs(t)
	require.Error(t, err, "accepted YAML as TOML")
}

func TestTUISettings(t *testing.T) {
	testutil.Home(t)
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "spotplay", "config.toml")
	check := func(theme, images string, args ...string) {
		t.Helper()
		fs := pflag.NewFlagSet("tui", pflag.ContinueOnError)
		Register(fs)
		RegisterTUI(fs)
		require.NoError(t, fs.Parse(args))
		settings, err := Load(fs)
		require.NoError(t, err)
		require.Equal(t, theme, settings.Theme)
		require.Equal(t, images, settings.ImageProtocol)
	}
	check("auto", "auto")
	writeFixture(t, path, "theme = 'gruvbox-light'\nimage-protocol = 'none'\n")
	check("gruvbox-light", "none")
	t.Setenv("SPOTPLAY_THEME", "gruvbox-dark")
	t.Setenv("SPOTPLAY_IMAGE_PROTOCOL", "kitty")
	check("gruvbox-dark", "kitty")
	check("auto", "iterm2", "--theme=auto", "--image-protocol=iterm2")

	// Other commands don't validate TUI settings, so a bad value can't break them.
	t.Setenv("SPOTPLAY_THEME", "neon")
	settings, err := loadArgs(t)
	require.NoError(t, err)
	require.Equal(t, "neon", settings.Theme)
}

func TestDefaultWithoutAbsoluteXDG(t *testing.T) {
	testutil.Home(t)
	want := filepath.Join(os.Getenv("HOME"), ".config", "spotplay", "config.toml")
	for _, xdg := range []string{"", "relative"} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		s, err := loadArgs(t)
		require.NoError(t, err, "XDG_CONFIG_HOME=%q", xdg)
		require.Equal(t, want, s.Path, "XDG_CONFIG_HOME=%q", xdg)
	}
}

func TestExplicitConfig(t *testing.T) {
	testutil.Home(t)
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "settings.yaml")
	t.Setenv("SPOTPLAY_CONFIG", path)
	_, err := loadArgs(t)
	require.Error(t, err, "explicit missing SPOTPLAY_CONFIG was ignored")
	writeFixture(t, path, "theme: gruvbox-dark\n")
	_, err = loadArgs(t, "--config", "missing.toml")
	require.Error(t, err, "explicit missing config was ignored")
	s, err := loadArgs(t)
	require.NoError(t, err)
	require.Equal(t, path, s.Path)
	require.Equal(t, "gruvbox-dark", s.Theme)
	writeFixture(t, "other.toml", "theme = 'gruvbox-light'\n")
	s, err = loadArgs(t, "--config", "other.toml")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "other.toml"), s.Path)
	require.Equal(t, "gruvbox-light", s.Theme)
}
