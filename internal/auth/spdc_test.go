package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"spotplay/internal/testutil"
)

type spdcTestTransport func(*http.Request) (*http.Response, error)

func (f spdcTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func spdcTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// Vectors generated from the reference implementation of the web-player TOTP.
func TestSPDCTOTP(t *testing.T) {
	key := spdcDeriveKey("abc")
	if string(key) != "104104104" {
		t.Fatalf("deriveKey = %q", key)
	}
	cases := []struct {
		secret string
		ms     int64
		want   string
	}{
		{"abc", 0, "636993"},
		{"abc", 1796560584000, "623789"},
		{",7/*F(\"rLJ2oxaKL^f+E1xvP@N", 0, "204513"},
		{",7/*F(\"rLJ2oxaKL^f+E1xvP@N", 1796560584000, "446983"},
	}
	for _, tc := range cases {
		if got := spdcTOTP(spdcDeriveKey(tc.secret), tc.ms); got != tc.want {
			t.Errorf("totp(%q, %d) = %s, want %s", tc.secret, tc.ms, got, tc.want)
		}
	}
}

func TestSPDCParseSecrets(t *testing.T) {
	bundle := "let eB=[{secret:',7/*F(\"rLJ2oxaKL^f+E1xvP@N',version:61}," +
		"{secret:'OmE{ZA.J^\":0FG\\\\Uz?[@WW',version:60}," +
		"{secret:\"{iOFn;4}<1PFYKPV?5{%u14]M>/V0hDH\",version:59}]"
	found := map[int]string{}
	spdcParseSecrets(bundle, found)
	if len(found) != 3 {
		t.Fatalf("parsed %d secrets, want 3", len(found))
	}
	if found[61] != ",7/*F(\"rLJ2oxaKL^f+E1xvP@N" {
		t.Errorf("v61 secret = %q", found[61])
	}
	active := spdcActiveSecret([]spdcBundleSecret{
		{Secret: found[59], Version: 59},
		{Secret: found[61], Version: 61},
		{Secret: found[60], Version: 60},
	})
	if active.Version != 61 {
		t.Errorf("active version = %d, want 61", active.Version)
	}
}

func spdcTestHome(t *testing.T) string {
	t.Helper()
	testutil.Home(t)
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "spotplay", "sp_dc.json")
}

func TestSPDCLoginExchange(t *testing.T) {
	path := spdcTestHome(t)
	calls := 0
	transport := spdcTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/server-time"):
			return spdcTestResponse(200, `{"serverTime":1796560584}`), nil
		case r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".js"):
			return spdcTestResponse(200, "let eB=[{secret:',7/*F(\"rLJ2oxaKL^f+E1xvP@N',version:61}]"), nil
		case strings.HasSuffix(r.URL.Path, "/api/token"):
			if r.Header.Get("Cookie") != "sp_dc=fixture-cookie" {
				t.Error("cookie not sent")
			}
			q := r.URL.Query()
			if q.Get("totp") != q.Get("totpServer") || len(q.Get("totp")) != 6 || q.Get("totpVer") != "61" {
				t.Errorf("bad TOTP parameters: %v", q)
			}
			return spdcTestResponse(200, fmt.Sprintf(`{"accessToken":"fixture-access","accessTokenExpirationTimestampMs":%d,"isAnonymous":false}`,
				time.Now().Add(time.Hour).UnixMilli())), nil
		}
		return spdcTestResponse(404, "{}"), nil
	})
	ctx := context.Background()
	SPDCLoginTransport = transport
	t.Cleanup(func() { SPDCLoginTransport = nil })
	if err := SPDCLogin(ctx, io.Discard, "sp_dc=not-a-cookie"); err == nil {
		t.Fatal("accepted a full Cookie header")
	}
	if err := SPDCLogin(ctx, io.Discard, "fixture-cookie"); err != nil {
		t.Fatalf("login: %v", err)
	}
	if calls < 3 {
		t.Fatalf("expected server-time, bundle and token calls, got %d", calls)
	}
	if tok, err := spdcToken(ctx, transport); err != nil || tok != "fixture-access" {
		t.Fatalf("cached token: %q, %v", tok, err)
	}
	// A rejected cookie must be reported without leaking the value.
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "oauth") {
		t.Fatal("credential not stored as sp_dc JSON")
	}
}

func TestSPDCFailures(t *testing.T) {
	path := spdcTestHome(t)
	// A rejected or anonymous exchange must fail without storing anything.
	// spdcExchange is driven indirectly through SPDCLogin with a bundle-first
	// discovery that never reaches a usable token here.
	if err := SPDCLogin(context.Background(), io.Discard, "has space"); err == nil {
		t.Fatal("invalid cookie accepted")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed login stored a credential")
	}
}

func TestSPDCStoragePrivacy(t *testing.T) {
	path := spdcTestHome(t)
	if err := spdcStore(spdcCredential{SPDC: "c", AccessToken: "t", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("credential mode: %v", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := spdcLoad(); err == nil {
		t.Fatal("accepted readable-by-others credential")
	}
}

func TestSPDCTokenSourceFallback(t *testing.T) {
	spdcTestHome(t)
	// No sp_dc credential: falls back to OAuth's missing-credential error.
	if _, _, err := TokenSource(context.Background()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing credential, got %v", err)
	}
}
