package main

import (
	"os"
	"strings"
	"testing"
)

func TestPlayerTransportSelection(t *testing.T) {
	privateTestHome(t)
	root, err := profileRoot(true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	assertPrivate := func(want bool) {
		t.Helper()
		got, err := usePrivatePlayer()
		if err != nil || got != want {
			t.Fatalf("private Connect selected=%t, want %t: %v", got, want, err)
		}
	}

	assertPrivate(false)
	prefs := profilePreference{
		Mode:       "cookies",
		Browser:    "chrome",
		Generation: "browser-" + strings.Repeat("a", 32),
	}
	if err := profileWrite(root, prefs); err != nil {
		t.Fatal(err)
	}
	assertPrivate(true)

	// An explicitly supplied bearer wins over the browser preference.
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "fixture-token")
	assertPrivate(false)

	if err := os.Unsetenv("SPOTPLAY_ACCESS_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := profileWrite(root, profilePreference{Mode: "oauth"}); err != nil {
		t.Fatal(err)
	}
	assertPrivate(false)

	t.Setenv("SPOTPLAY_SP_DC", "fixture-cookie")
	assertPrivate(true)
}
