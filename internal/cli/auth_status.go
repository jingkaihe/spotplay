package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"spotplay/internal/auth"
	"spotplay/internal/spotify"
)

type authCooldownStatus struct {
	State             string     `json:"state"`
	Until             *time.Time `json:"until,omitempty"`
	RetryAfterSeconds int64      `json:"retry_after_seconds,omitempty"`
	Advice            string     `json:"advice,omitempty"`
}

func describeAuthCooldown(now, until time.Time, err error) authCooldownStatus {
	deadline := until.UTC()
	if err != nil || deadline.Year() < 0 || deadline.Year() > 9999 {
		return authCooldownStatus{State: "unknown", Advice: "Cannot read the local Spotify API cooldown."}
	}
	if !until.After(now) {
		return authCooldownStatus{State: "none"}
	}
	seconds := until.Unix() - now.Unix()
	if until.Nanosecond() > now.Nanosecond() {
		seconds++ // don't advise retrying even a fraction of a second early
	}
	return authCooldownStatus{
		State:             "active",
		Until:             &deadline,
		RetryAfterSeconds: seconds,
		Advice:            "Wait the full delay before retrying. If rate limiting persists, see 'spotplay help auth'.",
	}
}

func authStatus(out io.Writer, jsonMode bool) error {
	now := time.Now()
	until, err := spotify.ActiveCooldown(now)
	return writeAuthStatus(out, jsonMode, auth.Inspect(), describeAuthCooldown(now, until, err))
}

func writeAuthStatus(out io.Writer, jsonMode bool, s auth.LocalStatus, cooldown authCooldownStatus) error {
	const validation = "not checked"
	if jsonMode {
		return json.NewEncoder(out).Encode(struct {
			auth.LocalStatus
			ServerValidation string             `json:"server_validation"`
			Cooldown         authCooldownStatus `json:"api_cooldown"`
		}{s, validation, cooldown})
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Credential source: %s\n", s.Source)
	configured := "not configured"
	if s.Configured {
		configured = "configured"
	}
	fmt.Fprintf(&text, "Local credentials: %s\nSpotify server validation: %s\n", configured, validation)
	expiry := "unknown"
	if s.CachedExpiry != nil {
		expiry = s.CachedExpiry.Format(time.RFC3339Nano)
	}
	fmt.Fprintf(&text, "Cached token expiry: %s\n", expiry)
	if s.Issue != "" {
		fmt.Fprintln(&text, s.Issue)
	}
	fmt.Fprintf(&text, "Spotify API cooldown: %s", cooldown.State)
	if cooldown.Until != nil {
		fmt.Fprintf(&text, " until %s (%d seconds remaining)", cooldown.Until.Format(time.RFC3339Nano), cooldown.RetryAfterSeconds)
	}
	text.WriteByte('\n')
	if cooldown.Advice != "" {
		fmt.Fprintln(&text, cooldown.Advice)
	}
	_, err := io.WriteString(out, text.String())
	return err
}
