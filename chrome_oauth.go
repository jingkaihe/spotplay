package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
)

var numberedChromeProfile = regexp.MustCompile(`^Profile [1-9][0-9]*$`)

// validChromeProfile accepts Chrome directory names, not display names or paths.
// Callers that want the default profile must pass "Default" explicitly.
func validChromeProfile(name string) bool {
	return name == "Default" || numberedChromeProfile.MatchString(name)
}

func oauthLoginInChrome(ctx context.Context, out io.Writer, profile string) error {
	if !validChromeProfile(profile) {
		return errors.New("Spotify OAuth: Chrome profile must be Default or Profile N (a positive integer)")
	}
	openURL := func(loginURL string) error {
		return launchChromeOAuth(profile, loginURL, oauthChromeCandidates())
	}
	return oauthLoginWith(ctx, out, net.Listen, nil, openURL)
}

// Only look for the regular Google Chrome executable, never its profile data.
func oauthChromeCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		const binary = "Google Chrome.app/Contents/MacOS/Google Chrome"
		paths := []string{filepath.Join("/Applications", binary)}
		if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
			paths = append(paths, filepath.Join(home, "Applications", binary))
		}
		return paths
	case "windows":
		var paths []string
		for _, key := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if root := os.Getenv(key); filepath.IsAbs(root) {
				paths = append(paths, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
		return paths
	case "linux":
		return []string{"/opt/google/chrome/chrome", "google-chrome-stable", "google-chrome"}
	default:
		return nil
	}
}

func launchChromeOAuth(profile, loginURL string, candidates []string) error {
	for _, candidate := range candidates {
		exe, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		cmd := oauthChromeCommand(exe, profile, loginURL)
		if err := cmd.Start(); err != nil {
			return err
		}
		// The regular browser belongs to the user, not to the OAuth context.
		return cmd.Process.Release()
	}
	return errors.New("Google Chrome executable not found")
}

func oauthChromeCommand(exe, profile, loginURL string) *exec.Cmd {
	cmd := exec.Command(exe, "--profile-directory="+profile, loginURL)
	// Preserve desktop and config locations without forwarding CLI credentials.
	cmd.Env = []string{}
	for _, key := range []string{
		"PATH", "HOME", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "LC_CTYPE",
		"SystemRoot", "LOCALAPPDATA", "APPDATA", "USERPROFILE", "ProgramFiles", "ProgramFiles(x86)",
		"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
		"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS",
	} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd
}
