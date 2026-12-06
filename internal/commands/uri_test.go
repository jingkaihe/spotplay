package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpotifyURIValidation(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	for _, arg := range []string{
		id,
		"spotify:track:" + id,
		"https://open.spotify.com/intl-de/track/" + id + "?si=share",
	} {
		got, err := SpotifyURI(arg, "track", "track")
		require.NoError(t, err, arg)
		require.Equal(t, "spotify:track:"+id, got, arg)
	}
	for _, arg := range []string{
		"https://open.spotify.com.other.test/track/" + id,
		"http://open.spotify.com/track/" + id,
		"spotify:track:short",
		"spotify:album:" + id,
		"https://user@open.spotify.com/track/" + id,
	} {
		_, err := SpotifyURI(arg, "track", "track")
		assert.Error(t, err, "accepted %s", arg)
	}
	got, err := SpotifyURI("spotify:user:spotify", "", "user")
	require.NoError(t, err, "legacy user ID rejected")
	require.Equal(t, "spotify:user:spotify", got)
}
