package commands

import "net/url"

// BodyURIs reads a string-array field from a request body, whether the builder
// stored it as []string or []map[string]string.
func BodyURIs(body any, field string) []string {
	m, _ := body.(map[string]any)
	if m == nil {
		return nil
	}
	switch values := m[field].(type) {
	case []string:
		return values
	case []any:
		out := make([]string, 0, len(values))
		for _, v := range values {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []map[string]string:
		out := make([]string, 0, len(values))
		for _, v := range values {
			out = append(out, v["uri"])
		}
		return out
	}
	return nil
}

// Request describes a Spotify operation in Web API terms, which the backends
// translate, and how to display its response.
type Request struct {
	Method, Path, View string
	Query              url.Values
	Body               any
}
