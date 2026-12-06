package spotify

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"spotplay/internal/auth"
	"spotplay/internal/commands"
)

// Execute sends a command subject to the shared cooldown. With wait enabled,
// reads may wait for the cooldown and retry once; writes are never retried.
func Execute(ctx context.Context, r commands.Request, transport string, wait bool, notices io.Writer) ([]byte, error) {
	return withRateLimit(ctx, r, wait, notices, func(ctx context.Context, r commands.Request) ([]byte, error) {
		return spotifyCommand(ctx, r, transport)
	})
}

// Route by capability and requested transport, never in response to an error.
// Both transports are subject to the same local cooldown. Catalog operations
// don't exist in the Connect device-control protocol.
func spotifyCommand(ctx context.Context, r commands.Request, transport string) ([]byte, error) {
	if transport != "auto" && transport != "connect" && transport != "web" {
		return nil, errors.New("--transport must be auto, connect, or web")
	}
	player := r.Path == "/me/player" || strings.HasPrefix(r.Path, "/me/player/")
	if transport == "connect" && !player {
		return nil, errors.New("library, playlists and search require the Web API; Connect is for player commands")
	}
	token, err := auth.Token(ctx)
	if err != nil {
		return nil, err
	}
	if transport == "connect" {
		credentials := connectAuth{
			AccessToken: token,
			ClientToken: os.Getenv("SPOTPLAY_CONNECT_CLIENT_TOKEN"),
		}
		return connectPlayer(ctx, credentials, r)
	}
	return callAPI(ctx, spotifyHTTP(), "https://api.spotify.com/v1", token, r)
}
