package commands

import "net/url"

// Request describes a Spotify Web API call and how to display its response.
type Request struct {
	Method, Path, View string
	Query              url.Values
	Body               any
}
