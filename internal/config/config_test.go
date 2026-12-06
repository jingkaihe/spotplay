package config

import (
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

func TestPrecedence(t *testing.T) {
	testutil.Home(t)
	check := func(want Settings, args ...string) {
		t.Helper()
		got, err := loadArgs(t, args...)
		if err != nil || got != want {
			t.Fatalf("%v: got %#v, %v; want %#v", args, got, err, want)
		}
	}
	check(Settings{Transport: "auto"})
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "spotplay")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := []byte("transport: connect\nclient-id: fixture-file\njson: true\n")
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	check(Settings{Transport: "connect", ClientID: "fixture-file", JSON: true})
	t.Setenv("SPOTPLAY_CLIENT_ID", "fixture-env")
	t.Setenv("SPOTPLAY_TRANSPORT", "web")
	t.Setenv("SPOTPLAY_WAIT", "true")
	check(Settings{Transport: "web", ClientID: "fixture-env", JSON: true, Wait: true})
	check(Settings{Transport: "auto", ClientID: "fixture-flag", Wait: true},
		"--client-id=fixture-flag", "--transport=auto", "--json=false")
}

func TestExplicitConfig(t *testing.T) {
	testutil.Home(t)
	path := filepath.Join(t.TempDir(), "settings.yaml")
	if _, err := loadArgs(t, "--config", path); err == nil {
		t.Fatal("explicit missing config was ignored")
	}
	if err := os.WriteFile(path, []byte("client-id: fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPOTPLAY_CONFIG", path)
	s, err := loadArgs(t)
	if err != nil || s.ClientID != "fixture" {
		t.Fatalf("explicit config not loaded: %v", err)
	}
	if _, err := loadArgs(t, "--transport", "unknown"); err == nil {
		t.Fatal("accepted invalid transport")
	}
}
