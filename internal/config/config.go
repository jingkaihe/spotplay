// Package config resolves non-secret CLI settings for a single invocation.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type Settings struct {
	// Path is the selected settings file, even when the default doesn't exist yet.
	Path      string
	JSON      bool
	Wait      bool
	Transport string
	ClientID  string
	AuthMode  string
	// Theme and ImageProtocol configure 'spotplay tui', which validates them,
	// so a bad TUI setting never breaks other commands.
	Theme         string
	ImageProtocol string
}

const (
	AuthModeCookies = "cookies"
	AuthModeOAuth   = "oauth"
)

// Register adds the shared settings flags to the root command's persistent flag set.
func Register(flags *pflag.FlagSet) {
	flags.String("config", "", "path to a TOML or YAML settings file")
	flags.Bool("json", false, "print JSON instead of text")
	flags.Bool("wait", false, "wait for the API cooldown on reads")
	flags.String("transport", "auto", "auto, web or connect")
	flags.String("client-id", "", "Spotify OAuth app client ID")
	flags.String("auth-mode", AuthModeCookies, "cookies or oauth")
}

// RegisterTUI adds the TUI settings flags to the tui command's flag set.
func RegisterTUI(flags *pflag.FlagSet) {
	flags.String("theme", "auto", "auto, gruvbox-dark or gruvbox-light")
	flags.String("image-protocol", "auto", "cover art: auto, kitty, iterm2 or none")
}

// Load resolves flags over environment variables over saved settings over defaults.
// It does not write settings or access OAuth credentials.
func Load(flags *pflag.FlagSet) (Settings, error) {
	v := viper.New()
	v.SetEnvPrefix("SPOTPLAY")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()
	// Defaults for settings whose flags only some commands register.
	v.SetDefault("theme", "auto")
	v.SetDefault("image-protocol", "auto")
	if err := v.BindPFlags(flags); err != nil {
		return Settings{}, err
	}
	path, err := readSettings(v)
	if err != nil {
		return Settings{}, err
	}
	settings := Settings{
		Path:      path,
		JSON:      v.GetBool("json"),
		Wait:      v.GetBool("wait"),
		Transport: v.GetString("transport"),
		ClientID:  v.GetString("client-id"),
		AuthMode:  v.GetString("auth-mode"),

		Theme:         v.GetString("theme"),
		ImageProtocol: v.GetString("image-protocol"),
	}
	switch settings.Transport {
	case "auto", "web", "connect":
	default:
		return Settings{}, errors.New("transport must be auto, web, or connect")
	}
	switch settings.AuthMode {
	case AuthModeCookies, AuthModeOAuth:
	default:
		return Settings{}, errors.New("auth-mode must be cookies or oauth")
	}
	return settings, nil
}

func readSettings(v *viper.Viper) (string, error) {
	if explicit := v.GetString("config"); explicit != "" {
		path, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return path, readFile(v, path)
	}

	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	path := filepath.Join(base, "spotplay", "config.toml")
	if err := readFile(v, path); !errors.Is(err, os.ErrNotExist) {
		return path, err
	}
	// A relative XDG_CONFIG_HOME can make the old OS directory unavailable.
	if dir, err := os.UserConfigDir(); err == nil {
		legacy := filepath.Join(dir, "spotplay", "config.yaml")
		if err := readFile(v, legacy); !errors.Is(err, os.ErrNotExist) {
			return legacy, err
		}
	}
	return path, nil
}

func fileFormat(path string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".toml":
		return "toml", nil
	case ".yaml", ".yml":
		return "yaml", nil
	default:
		return "", fmt.Errorf("settings file %q must have a .toml, .yaml or .yml extension", path)
	}
}

const utf8BOM = "\xef\xbb\xbf"

func readFile(v *viper.Viper, path string) error {
	format, err := fileFormat(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cannot read settings: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("settings file %q is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if format == "toml" {
		data = bytes.TrimPrefix(data, []byte(utf8BOM))
	}
	v.SetConfigType(format)
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		// Parser errors may include values from the user's config.
		return fmt.Errorf("cannot read settings from %q; check the path and %s syntax", path, strings.ToUpper(format))
	}
	return nil
}
