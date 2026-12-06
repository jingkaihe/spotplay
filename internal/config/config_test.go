package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"spotplay/internal/flags"
	"spotplay/internal/testutil"
)

func loadArgs(t *testing.T, args ...string) (Settings, error) {
	t.Helper()
	fs := flags.New("spotplay")
	Register(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return Load(fs)
}

func writeFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: got %q, %v; want %q", path, got, err, want)
	}
}

func TestPrecedence(t *testing.T) {
	testutil.Home(t)
	check := func(want Settings, args ...string) {
		t.Helper()
		got, err := loadArgs(t, args...)
		if err != nil || got != want {
			t.Fatalf("%v: got %#v, %v; want %#v", args, got, err, want)
		}
	}
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "spotplay", "config.toml")
	check(Settings{Path: path, Transport: "auto"})
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load created a settings directory: %v", err)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(base, "spotplay", "config.yaml")
	const legacyData = "client-id: fixture-legacy\nwait: true\n"
	writeFixture(t, legacy, legacyData)
	check(Settings{Path: legacy, Transport: "auto", ClientID: "fixture-legacy", Wait: true})
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load migrated legacy settings: %v", err)
	}
	const data = "transport = 'connect'\nclient-id = 'fixture-file'\njson = true\n"
	writeFixture(t, path, data)
	check(Settings{Path: path, Transport: "connect", ClientID: "fixture-file", JSON: true})
	t.Setenv("SPOTPLAY_CLIENT_ID", "fixture-env")
	t.Setenv("SPOTPLAY_TRANSPORT", "web")
	t.Setenv("SPOTPLAY_WAIT", "true")
	check(Settings{Path: path, Transport: "web", ClientID: "fixture-env", JSON: true, Wait: true})
	check(Settings{Path: path, Transport: "auto", ClientID: "fixture-flag", Wait: true},
		"--client-id=fixture-flag", "--transport=auto", "--json=false")
	checkFile(t, path, data)
	checkFile(t, legacy, legacyData)

	writeFixture(t, path, legacyData)
	if _, err := loadArgs(t); err == nil {
		t.Fatal("accepted YAML as TOML or fell back on a parse error")
	}
}

func TestDefaultWithoutAbsoluteXDG(t *testing.T) {
	testutil.Home(t)
	want := filepath.Join(os.Getenv("HOME"), ".config", "spotplay", "config.toml")
	for _, xdg := range []string{"", "relative"} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		s, err := loadArgs(t)
		if err != nil || s.Path != want {
			t.Fatalf("XDG_CONFIG_HOME=%q: got %q, %v; want %q", xdg, s.Path, err, want)
		}
	}
}

func TestExplicitConfig(t *testing.T) {
	testutil.Home(t)
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "settings.yaml")
	t.Setenv("SPOTPLAY_CONFIG", path)
	if _, err := loadArgs(t); err == nil {
		t.Fatal("explicit missing SPOTPLAY_CONFIG was ignored")
	}
	writeFixture(t, path, "client-id: fixture\n")
	if _, err := loadArgs(t, "--config", "missing.toml"); err == nil {
		t.Fatal("explicit missing config was ignored")
	}
	s, err := loadArgs(t)
	if err != nil || s.Path != path || s.ClientID != "fixture" {
		t.Fatalf("SPOTPLAY_CONFIG: got %#v, %v", s, err)
	}
	writeFixture(t, "other.toml", "client-id = 'another'\n")
	s, err = loadArgs(t, "--config", "other.toml")
	if err != nil || s.Path != filepath.Join(dir, "other.toml") || s.ClientID != "another" {
		t.Fatalf("--config: got %#v, %v", s, err)
	}
	if _, err := loadArgs(t, "--transport", "unknown"); err == nil {
		t.Fatal("accepted invalid transport")
	}
}
