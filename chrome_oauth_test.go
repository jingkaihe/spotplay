package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValidChromeProfile(t *testing.T) {
	for _, name := range []string{"Default", "Profile 1", "Profile 21"} {
		if !validChromeProfile(name) {
			t.Errorf("valid profile rejected: %q", name)
		}
	}
	for _, name := range []string{
		"", "default", "Work", "Guest Profile", "System Profile", "Profile", "Profile 0",
		"Profile 01", "Profile -1", "Profile +1", "Profile １", "Profile  1", "Profile 1\n",
		"../Default", "Profile 1/Default", "Profile 1\\Default", "--incognito", "Default\x00",
	} {
		if validChromeProfile(name) {
			t.Errorf("invalid profile accepted: %q", name)
		}
	}
}

func TestOAuthLoginInChromeRejectsInvalidProfile(t *testing.T) {
	t.Setenv("SPOTPLAY_CLIENT_ID", "")
	var out strings.Builder
	err := oauthLoginInChrome(context.Background(), &out, "../secret-profile")
	if err == nil || !strings.Contains(err.Error(), "Chrome profile") || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a profile validation error before starting login")
	}
	if out.Len() != 0 {
		t.Fatal("printed a URL for an invalid profile")
	}
}

func TestOAuthChromeCommand(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Google Chrome")
	const loginURL = "https://accounts.spotify.com/authorize?client_id=test&scope=one+two&state=test-state"
	t.Setenv("SPOTPLAY_ACCESS_TOKEN", "test-secret")
	for _, profile := range []string{"Default", "Profile 12"} {
		cmd := oauthChromeCommand(exe, profile, loginURL)
		want := []string{exe, "--profile-directory=" + profile, loginURL}
		if cmd.Path != exe || !slices.Equal(cmd.Args, want) {
			t.Fatalf("unexpected Chrome invocation: %q", cmd.Args)
		}
		if slices.Contains(cmd.Environ(), "SPOTPLAY_ACCESS_TOKEN=test-secret") {
			t.Fatal("forwarded CLI credentials to Chrome")
		}
	}
}

func TestLaunchChromeOAuthFailure(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "chrome.exe")
	const loginURL = "https://accounts.spotify.com/authorize?state=test-state"
	if err := launchChromeOAuth("Default", loginURL, []string{exe}); err == nil {
		t.Fatal("missing executable reported success")
	}
	if err := os.WriteFile(exe, []byte("not an executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := launchChromeOAuth("Default", loginURL, []string{exe}); err == nil {
		t.Fatal("failed process start reported success")
	}
}
