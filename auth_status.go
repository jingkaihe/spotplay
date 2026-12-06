package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Only display-safe fields belong here. Never render a stored credential,
// profile generation, or filesystem error.
type localAuthStatus struct {
	Source       string     `json:"source"`
	Browser      string     `json:"browser,omitempty"`
	Configured   bool       `json:"configured"`
	CachedExpiry *time.Time `json:"cached_token_expires_at"`
	Issue        string     `json:"issue,omitempty"`
}

// Mirror accessToken's priority without calling any token provider. A broken
// higher-priority source blocks fallback just as it does on an API request.
func inspectLocalAuth() localAuthStatus {
	if os.Getenv("SPOTPLAY_ACCESS_TOKEN") != "" {
		return localAuthStatus{Source: "SPOTPLAY_ACCESS_TOKEN", Configured: true}
	}
	cookie, file := os.Getenv("SPOTPLAY_SP_DC"), os.Getenv("SPOTPLAY_COOKIE_FILE")
	if cookie != "" && file != "" {
		return localAuthStatus{Source: "conflicting overrides", Issue: "Set only one of SPOTPLAY_SP_DC and SPOTPLAY_COOKIE_FILE."}
	}
	if cookie != "" || file != "" {
		s := localAuthStatus{Source: "SPOTPLAY_SP_DC"}
		if file != "" {
			s.Source = "SPOTPLAY_COOKIE_FILE"
			b, err := readPrivate(file, 4097)
			if err != nil {
				s.Issue = "Cannot read the cookie file; check that it exists and is a private regular file."
				return s
			}
			cookie = strings.TrimSpace(string(b))
		}
		if !validCookieValue(cookie) {
			s.Issue = "Expected the sp_dc cookie value only, not a Cookie header."
			return s
		}
		s.Configured = true
		s.inspectWebCache(cookieKey(cookie))
		return s
	}

	r, err := profileRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return localAuthStatus{Source: "not configured"}
	}
	if err != nil {
		return localAuthStatus{Source: "unknown", Issue: "Cannot safely read the auth configuration directory."}
	}
	defer r.Close()
	p, err := profileRead(r)
	if err != nil {
		return localAuthStatus{Source: "unknown", Issue: "Auth settings are unreadable or invalid."}
	}
	if p.Mode == "cookies" {
		s := localAuthStatus{Source: "browser", Browser: p.Browser} // profileRead allowlists the browser
		if p.Browser != "chrome" {
			s.Issue = "Legacy browser profile; only Google Chrome is supported."
			return s
		}
		if owned, err := profileOwned(r, p.Generation); err != nil || !owned {
			s.Issue = "Dedicated browser profile is missing or unsafe; use 'spotplay auth --mode oauth' to sign in again."
			return s
		}
		s.Configured = true
		s.inspectWebCache(p.key())
		return s
	}

	// With no preference, older installations can still have a saved OAuth
	// credential. oauthLoad checks its permissions and contents but never refreshes.
	cred, err := oauthLoad()
	if errors.Is(err, os.ErrNotExist) {
		if p.Mode == "oauth" {
			return localAuthStatus{Source: "OAuth", Issue: "OAuth is selected but no saved credential was found."}
		}
		return localAuthStatus{Source: "not configured"}
	}
	if err != nil {
		return localAuthStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	}
	return localAuthStatus{Source: "OAuth", Configured: true, CachedExpiry: authStatusTime(cred.ExpiresAt)}
}

// A malformed timestamp outside the RFC3339 range must not break JSON output.
func authStatusTime(t time.Time) *time.Time {
	utc := t.UTC()
	if utc.Year() < 0 || utc.Year() > 9999 {
		return nil
	}
	return &utc
}

func (s *localAuthStatus) inspectWebCache(key string) {
	path, err := profileCachePath()
	if err != nil {
		s.Issue = "Cannot safely inspect the session cache."
		return
	}
	b, err := readPrivate(path, 32<<10)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var c cookieCache
	if err != nil || json.Unmarshal(b, &c) != nil {
		s.Issue = "Session cache is unreadable or invalid."
		return
	}
	if c.Key != key {
		return // another cookie or generation: never attribute its expiry
	}
	expires := authStatusTime(time.UnixMilli(c.Session.Expiry))
	// Expired sessions are useful diagnostics too. Require a signed-in token
	// with a positive, representable timestamp, not a currently usable token.
	if !c.Session.usable(time.Unix(0, 0)) || expires == nil {
		s.Issue = "Session cache has no signed-in token with a known expiry."
		return
	}
	s.CachedExpiry = expires
}

type authCooldownStatus struct {
	State             string     `json:"state"`
	Until             *time.Time `json:"until,omitempty"`
	RetryAfterSeconds int64      `json:"retry_after_seconds,omitempty"`
	Advice            string     `json:"advice,omitempty"`
}

func describeAuthCooldown(now, until time.Time, err error) authCooldownStatus {
	deadline := authStatusTime(until)
	if err != nil || deadline == nil {
		return authCooldownStatus{State: "unknown", Advice: "Cannot read the local Spotify API cooldown."}
	}
	if !until.After(now) {
		return authCooldownStatus{State: "none"}
	}
	seconds := until.Unix() - now.Unix()
	if until.Nanosecond() > now.Nanosecond() {
		seconds++ // don't advise retrying even a fraction of a second early
	}
	return authCooldownStatus{State: "active", Until: deadline, RetryAfterSeconds: seconds,
		Advice: "Wait the full delay before retrying. If rate limiting persists, see 'spotplay help auth'."}
}

func authStatus(out io.Writer, jsonMode bool) error {
	now := time.Now()
	until, err := activeCooldown(now)
	return writeAuthStatus(out, jsonMode, inspectLocalAuth(), describeAuthCooldown(now, until, err))
}

func writeAuthStatus(out io.Writer, jsonMode bool, s localAuthStatus, cooldown authCooldownStatus) error {
	const validation = "not checked"
	if jsonMode {
		return json.NewEncoder(out).Encode(struct {
			localAuthStatus
			ServerValidation string             `json:"server_validation"`
			Cooldown         authCooldownStatus `json:"api_cooldown"`
		}{s, validation, cooldown})
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Credential source: %s", s.Source)
	if s.Browser != "" {
		fmt.Fprintf(&text, " (%s)", s.Browser)
	}
	configured := "not configured"
	if s.Configured {
		configured = "configured"
	}
	fmt.Fprintf(&text, "\nLocal credentials: %s\nSpotify server validation: %s\n", configured, validation)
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
