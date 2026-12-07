package commands

import "net/url"

// BodyURIs reads a []string field, such as "uris", from a request body.
func BodyURIs(body any, field string) []string {
	m, _ := body.(map[string]any)
	uris, _ := m[field].([]string)
	return uris
}

// Request describes a Spotify operation in Web API terms, which the backends
// translate, and how to display its response.
type Request struct {
	Method, Path, View string
	Query              url.Values
	Body               any
}
