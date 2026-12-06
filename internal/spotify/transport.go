package spotify

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"

	"spotplay/internal/auth"
	"spotplay/internal/commands"
)

// Execute sends a command subject to the shared cooldown. With wait enabled,
// reads may wait for the cooldown and retry once; writes are never retried.
func Execute(ctx context.Context, r commands.Request, wait bool, notices io.Writer) ([]byte, error) {
	return withRateLimit(ctx, r, wait, notices, func(ctx context.Context, r commands.Request) ([]byte, error) {
		return spotifyCommand(ctx, r, notices)
	})
}

// Route by capability, never in response to an error. The sp_dc token comes
// from the web player, so player commands use the private Connect protocol
// and catalog commands use the pathfinder gateway the web player itself uses.
// Both are subject to the same local cooldown.
func spotifyCommand(ctx context.Context, r commands.Request, notices io.Writer) ([]byte, error) {
	token, err := auth.Token(ctx)
	if err != nil {
		return nil, err
	}
	if r.Path != "/me/player" && !strings.HasPrefix(r.Path, "/me/player/") {
		return callCatalog(ctx, spotifyHTTP(), token, r)
	}
	credentials := connectAuth{
		AccessToken: token,
		ClientToken: os.Getenv("SPOTPLAY_CONNECT_CLIENT_TOKEN"),
	}
	data, err := connectPlayer(ctx, credentials, r)
	if err != nil || !playerReadsTracks(r) {
		return data, err
	}
	// Track details come from the catalog.
	catalog := newPFClient(token)
	catalog.tracks = playerTracks
	return decoratePlayerTracks(ctx, catalog, data, notices)
}

func playerReadsTracks(r commands.Request) bool {
	return r.Method == http.MethodGet && (r.Path == "/me/player" || r.Path == "/me/player/queue")
}
