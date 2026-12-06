// Package config resolves non-secret CLI settings for a single invocation.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

type Settings struct {
	JSON      bool
	Wait      bool
	Transport string
	ClientID  string
}

// Register adds global flags before the command is parsed.
func Register(flags *pflag.FlagSet) {
	flags.String("config", "", "path to a YAML settings file")
	flags.Bool("json", false, "print JSON instead of text")
	flags.Bool("wait", false, "wait for the API cooldown on reads")
	flags.String("transport", "auto", "auto, web or connect")
	flags.String("client-id", "", "Spotify OAuth app client ID")
}

// Load applies flags over environment variables over YAML over defaults. Tokens
// are managed by the OAuth store, never by Viper or the settings file.
func Load(flags *pflag.FlagSet) (Settings, error) {
	v := viper.New()
	v.SetEnvPrefix("SPOTPLAY")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()
	if err := v.BindPFlags(flags); err != nil {
		return Settings{}, err
	}
	path := v.GetString("config")
	explicit := path != ""
	if !explicit {
		dir, err := os.UserConfigDir()
		if err != nil {
			return Settings{}, err
		}
		path = filepath.Join(dir, "spotplay", "config.yaml")
	}
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil && (explicit || !errors.Is(err, os.ErrNotExist)) {
		// Parser errors may include values from the user's config.
		return Settings{}, fmt.Errorf("cannot read settings from %q; check the path and YAML syntax", path)
	}
	settings := Settings{
		JSON:      v.GetBool("json"),
		Wait:      v.GetBool("wait"),
		Transport: v.GetString("transport"),
		ClientID:  v.GetString("client-id"),
	}
	switch settings.Transport {
	case "auto", "web", "connect":
		return settings, nil
	default:
		return Settings{}, errors.New("transport must be auto, web, or connect")
	}
}
