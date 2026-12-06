package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"spotplay/internal/config"
)

var clientIDInput = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func resolveClientID(ctx context.Context, streams Streams, settings config.Settings) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if id := strings.TrimSpace(settings.ClientID); id != "" {
		return id, nil
	}
	if streams.Terminal == nil {
		return "", errors.New("no Spotify Client ID configured; run 'spotplay auth' in a terminal, " +
			"or set SPOTPLAY_CLIENT_ID for non-interactive use")
	}
	if _, err := fmt.Fprint(streams.Err, setupInstructions+"\n\nSpotify Client ID: "); err != nil {
		return "", err
	}
	id, err := promptClientID(ctx, streams.Terminal)
	if err != nil {
		return "", err
	}
	if err := config.SaveClientID(settings.Path, id); err != nil {
		return "", fmt.Errorf("could not save the client ID: %w", err)
	}
	_, err = fmt.Fprintf(streams.Err, "Saved the client ID to %q.\n", settings.Path)
	return id, err
}

func promptClientID(ctx context.Context, terminal io.Reader) (string, error) {
	// A terminal read can block indefinitely. Ctrl-C must still stop the CLI
	// before it saves a setting or starts an OAuth listener.
	type answer struct {
		line string
		err  error
	}
	result := make(chan answer, 1)
	go func() {
		reader := bufio.NewReaderSize(terminal, 256)
		line, err := reader.ReadSlice('\n')
		result <- answer{string(line), err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a := <-result:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if a.err != nil && !errors.Is(a.err, io.EOF) {
			return "", errors.New("could not read the client ID; enter one short line")
		}
		id := strings.TrimSpace(a.line)
		if id == "" {
			return "", errors.New("no client ID entered; setup canceled")
		}
		if !clientIDInput.MatchString(id) {
			return "", errors.New("invalid client ID; paste only the Client ID from your Spotify app settings")
		}
		return id, nil
	}
}
