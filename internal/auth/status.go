package auth

import (
	"errors"
	"os"
	"time"
)

// LocalStatus contains only information safe to display about the saved OAuth credential.
type LocalStatus struct {
	Source       string     `json:"source"`
	Configured   bool       `json:"configured"`
	CachedExpiry *time.Time `json:"cached_token_expires_at"`
	Issue        string     `json:"issue,omitempty"`
}

// Inspect reports the saved credential and its cached expiry without refreshing it.
func Inspect() LocalStatus {
	if cred, err := spdcLoad(); err == nil {
		return LocalStatus{Source: "sp_dc", Configured: true, CachedExpiry: authStatusTime(cred.ExpiresAt)}
	} else if !errors.Is(err, os.ErrNotExist) {
		return LocalStatus{Source: "sp_dc", Issue: "Saved sp_dc credential is unreadable or invalid."}
	}
	cred, err := oauthLoad()
	if errors.Is(err, os.ErrNotExist) {
		return LocalStatus{Source: "not configured"}
	}
	if err != nil {
		return LocalStatus{Source: "OAuth", Issue: "Saved OAuth credential is unreadable or invalid."}
	}
	return LocalStatus{Source: "OAuth", Configured: true, CachedExpiry: authStatusTime(cred.ExpiresAt)}
}

// A malformed timestamp outside the RFC3339 range must not break JSON output.
func authStatusTime(t time.Time) *time.Time {
	utc := t.UTC()
	if utc.Year() < 0 || utc.Year() > 9999 {
		return nil
	}
	return &utc
}
