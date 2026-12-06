package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Optional real-Chrome integration test. All pages, credentials, cookie storage
// and token responses belong to this local fixture; no Spotify account is used.
func TestBrowserCookieFixture(t *testing.T) {
	if os.Getenv("SPOTPLAY_TEST_BROWSER") != "1" {
		t.Skip("set SPOTPLAY_TEST_BROWSER=1 to run with Chrome installed")
	}
	const raw = "fixture-sp-dc"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/token", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("sp_dc")
		anon := err != nil || c.Value != raw
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(webSession{"fixture-response", time.Now().Add(time.Hour).UnixMilli(), &anon})
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sp_dc", Value: raw, Path: "/", HttpOnly: true, Secure: true, MaxAge: 3600})
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<script>(async()=>{await (await fetch('/api/token')).json(); if(location.pathname==='/interactive'){await fetch('/login',{method:'POST'}); await (await fetch('/api/token')).json();}})()</script>`)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	// Pin only this loopback server's test certificate in the disposable browser.
	spki := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	drive := func(profile, path, cookie string, interactive bool) (webSession, error) {
		ctx, end := context.WithTimeout(context.Background(), 15*time.Second)
		defer end()
		opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
		opts = append(opts, chromedp.UserDataDir(profile), chromedp.Flag("ignore-certificate-errors-spki-list", base64.StdEncoding.EncodeToString(spki[:])))
		if exe := os.Getenv("SPOTPLAY_BROWSER"); exe != "" {
			opts = append(opts, chromedp.ExecPath(exe))
		}
		alloc, ca := chromedp.NewExecAllocator(ctx, opts...)
		defer ca()
		tab, ct := chromedp.NewContext(alloc)
		defer ct()
		s, err := sessionFromPage(tab, cookie, srv.URL+path, func(u string) bool { return u == srv.URL+"/api/token" }, interactive)
		if err == nil {
			err = chromedp.Cancel(tab)
		}
		return s, err
	}
	profile := t.TempDir()
	for _, tc := range []struct {
		name, profile, path, cookie string
		interactive, ok             bool
	}{{"anonymous", t.TempDir(), "/", "", false, false}, {"explicit-cookie", t.TempDir(), "/", raw, false, true}, {"sign-in", profile, "/interactive", "", true, true}, {"reuse-persisted-profile", profile, "/", "", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := drive(tc.profile, tc.path, tc.cookie, tc.interactive)
			if !tc.ok {
				if err == nil || !strings.Contains(err.Error(), "signed-in session") {
					t.Fatalf("expected anonymous rejection, got %v", err)
				}
				return
			}
			if err != nil || s.Token != "fixture-response" {
				t.Fatalf("signed-in fixture: %v", err)
			}
		})
	}
}
