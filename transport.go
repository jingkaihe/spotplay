package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Route by capability and configured source, never in response to an error.
// Both transports are subject to the same local cooldown. Catalog operations
// don't exist in the Connect device-control protocol.
func spotifyCommand(ctx context.Context, r request, transport string) ([]byte, error) {
	if transport != "auto" && transport != "connect" && transport != "web" {
		return nil, errors.New("--transport must be auto, connect, or web")
	}
	player := r.Path == "/me/player" || strings.HasPrefix(r.Path, "/me/player/")
	if transport == "connect" && !player {
		return nil, errors.New("library, playlists and search require the Web API; Connect is for player commands")
	}
	private := transport == "connect"
	if player && transport == "auto" {
		var err error
		private, err = usePrivatePlayer()
		if err != nil {
			return nil, err
		}
	}
	token, err := accessToken(ctx)
	if err != nil {
		return nil, err
	}
	if private {
		auth := connectAuth{
			AccessToken: token,
			ClientToken: os.Getenv("SPOTPLAY_CONNECT_CLIENT_TOKEN"),
		}
		return connectPlayer(ctx, auth, r)
	}
	return callAPI(ctx, spotifyHTTP(), "https://api.spotify.com/v1", token, r)
}

func usePrivatePlayer() (bool, error) {
	// Pasted bearer tokens may be OAuth tokens: their source cannot be determined
	// offline. --transport connect explicitly opts one into the private protocol.
	if os.Getenv("SPOTPLAY_ACCESS_TOKEN") != "" {
		return false, nil
	}
	if os.Getenv("SPOTPLAY_SP_DC") != "" || os.Getenv("SPOTPLAY_COOKIE_FILE") != "" {
		return true, nil
	}
	root, err := profileRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking configured transport: %w", err)
	}
	defer root.Close()
	p, err := profileRead(root)
	return p.Mode == "cookies", err
}
