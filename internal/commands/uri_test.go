package commands

import "testing"

func TestSpotifyURIValidation(t *testing.T) {
	const id = "3n3Ppam7vgaVa1iaRUc9Lp"
	for _, arg := range []string{id, "spotify:track:" + id, "https://open.spotify.com/intl-de/track/" + id + "?si=share"} {
		got, err := SpotifyURI(arg, "track", "track")
		if err != nil || got != "spotify:track:"+id {
			t.Fatalf("%s: %v", arg, err)
		}
	}
	for _, arg := range []string{"https://open.spotify.com.other.test/track/" + id, "http://open.spotify.com/track/" + id, "spotify:track:short", "spotify:album:" + id, "https://user@open.spotify.com/track/" + id} {
		if _, e := SpotifyURI(arg, "track", "track"); e == nil {
			t.Errorf("accepted %s", arg)
		}
	}
	if got, err := SpotifyURI("spotify:user:spotify", "", "user"); err != nil || got != "spotify:user:spotify" {
		t.Fatal("legacy user ID rejected")
	}
}
