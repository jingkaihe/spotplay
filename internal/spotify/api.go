package spotify

import (
	"net/http"
	"strings"
	"time"
	"unicode"
)

// spotifyHTTP never follows redirects, so a bearer token is never forwarded.
func spotifyHTTP() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
