package auth

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	_ "modernc.org/sqlite"
)

func chromeEncryptForTest(t *testing.T, key []byte, host, value, hashMode string) []byte {
	t.Helper()
	plain := []byte(value)
	digest := sha256.Sum256([]byte(host))
	switch hashMode {
	case "prefix":
		plain = append(digest[:], plain...)
	case "suffix":
		plain = append(plain, digest[:]...)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(plain, plain)
	return append([]byte("v10"), plain...)
}

// Vector from the reference implementation of Chrome's key derivation.
func TestChromeDeriveKeyVector(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(key) != "397a97dbcc38a8fde14ac6735ec83f9d" {
		t.Fatalf("derived key = %x", key)
	}
}

func TestChromeDecrypt(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	if err != nil {
		t.Fatal(err)
	}
	const host = ".spotify.com"
	const value = "fixture-cookie-value-AQA9xyz"
	for _, mode := range []string{"plain", "prefix", "suffix"} {
		t.Run(mode, func(t *testing.T) {
			encrypted := chromeEncryptForTest(t, key, host, value, mode)
			got, err := chromeDecrypt(encrypted, key, host)
			if err != nil || got != value {
				t.Fatalf("mode %s: got %q, %v", mode, got, err)
			}
		})
	}
}

func TestChromeDecryptFailures(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	if err != nil {
		t.Fatal(err)
	}
	const host = ".spotify.com"
	encrypted := chromeEncryptForTest(t, key, host, "fixture", "prefix")
	if _, err := chromeDecrypt(append([]byte("v11"), encrypted[3:]...), key, host); err == nil {
		t.Error("accepted an unsupported cookie prefix")
	}
	if _, err := chromeDecrypt(encrypted[:len(encrypted)-1], key, host); err == nil {
		t.Error("accepted a truncated cookie")
	}
	if _, err := chromeDecrypt([]byte("v10"), key, host); err == nil {
		t.Error("accepted an empty cookie body")
	}
	wrongKey, err := chromeDeriveKey([]byte("wrong-test-key"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := chromeDecrypt(encrypted, wrongKey, host)
	if err == nil && got == "fixture" {
		t.Fatal("decrypted with the wrong key")
	}
}

func TestChromeProfiles(t *testing.T) {
	root := t.TempDir()
	touch := func(rel string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	touch("Default/Network/Cookies")
	touch("Profile 2/Network/Cookies")
	touch("Profile 10/Network/Cookies")
	touch("Profile 1/Cookies") // The pre-2024 layout.
	touch("NotAProfile/other")
	if err := os.MkdirAll(filepath.Join(root, "EmptyProfile"), 0700); err != nil {
		t.Fatal(err)
	}
	got := chromeProfiles(root)
	want := []string{"Default", "Profile 1", "Profile 2", "Profile 10"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("profiles = %v, want %v", got, want)
	}
}

// Seeds a real SQLite cookie database with the encrypted fixtures, exercising
// the modernc driver, the snapshot copy, and the row selection.
func TestChromeReadCookieEndToEnd(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	if err != nil {
		t.Fatal(err)
	}
	const value = "fixture-cookie-value-AQA9xyz"
	encrypted := chromeEncryptForTest(t, key, ".spotify.com", value, "prefix")

	root := t.TempDir()
	profile := filepath.Join(root, "Default", "Network")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(profile, "Cookies"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE cookies (
		creation_utc INTEGER PRIMARY KEY,
		host_key TEXT,
		name TEXT,
		encrypted_value BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	older := chromeEncryptForTest(t, key, ".spotify.com", "older-value", "prefix")
	if _, err := db.Exec("INSERT INTO cookies VALUES (100, '.spotify.com', 'sp_dc', ?)", older); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO cookies VALUES (200, '.spotify.com', 'sp_dc', ?)", encrypted); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	creation, host, got, err := chromeReadCookie(t.Context(), filepath.Join(root, "Default"))
	if err != nil {
		t.Fatal(err)
	}
	if creation != 200 || host != ".spotify.com" || !bytes.Equal(got, encrypted) {
		t.Fatalf("row = (%d, %q, %d bytes), %v", creation, host, len(got), err)
	}
	if value2, err := chromeDecrypt(got, key, host); err != nil || value2 != value {
		t.Fatalf("decrypt after read: %q, %v", value2, err)
	}

	// A profile without the cookie reports none without an error.
	empty := filepath.Join(root, "Empty")
	if err := os.MkdirAll(filepath.Join(empty, "Network"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, got2, err := chromeReadCookie(t.Context(), empty); err != nil || got2 != nil {
		t.Fatalf("empty profile: %v, %v", got2, err)
	}
}

func TestFindChromeSessionMissing(t *testing.T) {
	if _, err := findChromeSessionIn(t.Context(), t.TempDir()); !errors.Is(err, ErrNoBrowserCookie) {
		t.Fatalf("got %v, want ErrNoBrowserCookie", err)
	}
}

// Reads and decrypts the real Chrome cookie store. Never prints the value.
func TestLiveChromeSession(t *testing.T) {
	if os.Getenv("SPOTPLAY_LIVE_CHROME") != "1" {
		t.Skip("set SPOTPLAY_LIVE_CHROME=1 to read the real Chrome cookie store")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	session, err := FindChromeSPDC(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if session.Profile() == "" {
		t.Fatal("no profile reported")
	}
	value, err := session.Decrypt(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !spdcValidCookie(value) {
		t.Fatal("decrypted value is not a plausible sp_dc cookie")
	}
	t.Logf("profile %q, %d-byte cookie", session.Profile(), len(value))
}
