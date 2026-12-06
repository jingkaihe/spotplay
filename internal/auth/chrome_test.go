package auth

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, err)
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(plain, plain)
	return append([]byte("v10"), plain...)
}

// Vector from the reference implementation of Chrome's key derivation.
func TestChromeDeriveKeyVector(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	require.NoError(t, err)
	require.Equal(t, "397a97dbcc38a8fde14ac6735ec83f9d", hex.EncodeToString(key))
}

func TestChromeDecrypt(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	require.NoError(t, err)
	const host = ".spotify.com"
	const value = "fixture-cookie-value-AQA9xyz"
	for _, mode := range []string{"plain", "prefix", "suffix"} {
		t.Run(mode, func(t *testing.T) {
			encrypted := chromeEncryptForTest(t, key, host, value, mode)
			got, err := chromeDecrypt(encrypted, key, host)
			require.NoError(t, err)
			require.Equal(t, value, got)
		})
	}
}

func TestChromeDecryptFailures(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	require.NoError(t, err)
	const host = ".spotify.com"
	encrypted := chromeEncryptForTest(t, key, host, "fixture", "prefix")
	_, err = chromeDecrypt(append([]byte("v11"), encrypted[3:]...), key, host)
	assert.Error(t, err, "accepted an unsupported cookie prefix")
	_, err = chromeDecrypt(encrypted[:len(encrypted)-1], key, host)
	assert.Error(t, err, "accepted a truncated cookie")
	_, err = chromeDecrypt([]byte("v10"), key, host)
	assert.Error(t, err, "accepted an empty cookie body")
	wrongKey, err := chromeDeriveKey([]byte("wrong-test-key"))
	require.NoError(t, err)
	// A wrong key may still yield valid padding; only recovering the value fails.
	got, err := chromeDecrypt(encrypted, wrongKey, host)
	if err == nil {
		require.NotEqual(t, "fixture", got, "decrypted with the wrong key")
	}
}

func TestChromeProfiles(t *testing.T) {
	root := t.TempDir()
	touch := func(rel string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte("x"), 0600))
	}
	touch("Default/Network/Cookies")
	touch("Profile 2/Network/Cookies")
	touch("Profile 10/Network/Cookies")
	touch("Profile 1/Cookies") // The pre-2024 layout.
	touch("NotAProfile/other")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "EmptyProfile"), 0700))
	want := []string{"Default", "Profile 1", "Profile 2", "Profile 10"}
	require.Equal(t, want, chromeProfiles(root))
}

// Seeds a real SQLite cookie database with the encrypted fixtures, exercising
// the modernc driver, the snapshot copy, and the row selection.
func TestChromeReadCookieEndToEnd(t *testing.T) {
	key, err := chromeDeriveKey([]byte("chrome-test-key"))
	require.NoError(t, err)
	const value = "fixture-cookie-value-AQA9xyz"
	encrypted := chromeEncryptForTest(t, key, ".spotify.com", value, "prefix")

	root := t.TempDir()
	profile := filepath.Join(root, "Default", "Network")
	require.NoError(t, os.MkdirAll(profile, 0700))
	db, err := sql.Open("sqlite", "file:"+filepath.Join(profile, "Cookies"))
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE cookies (
		creation_utc INTEGER PRIMARY KEY,
		host_key TEXT,
		name TEXT,
		encrypted_value BLOB NOT NULL)`)
	require.NoError(t, err)
	older := chromeEncryptForTest(t, key, ".spotify.com", "older-value", "prefix")
	_, err = db.Exec("INSERT INTO cookies VALUES (100, '.spotify.com', 'sp_dc', ?)", older)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO cookies VALUES (200, '.spotify.com', 'sp_dc', ?)", encrypted)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	creation, host, got, err := chromeReadCookie(t.Context(), filepath.Join(root, "Default"))
	require.NoError(t, err)
	require.Equal(t, int64(200), creation)
	require.Equal(t, ".spotify.com", host)
	require.Equal(t, encrypted, got)
	value2, err := chromeDecrypt(got, key, host)
	require.NoError(t, err, "decrypt after read")
	require.Equal(t, value, value2)

	// A profile without the cookie reports none without an error.
	empty := filepath.Join(root, "Empty")
	require.NoError(t, os.MkdirAll(filepath.Join(empty, "Network"), 0700))
	_, _, got2, err := chromeReadCookie(t.Context(), empty)
	require.NoError(t, err)
	require.Nil(t, got2)
}

func TestFindChromeSessionMissing(t *testing.T) {
	_, err := findChromeSessionIn(t.Context(), t.TempDir())
	require.ErrorIs(t, err, ErrNoBrowserCookie)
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
	require.NoError(t, err)
	require.NotEmpty(t, session.Profile(), "no profile reported")
	value, err := session.Decrypt(t.Context())
	require.NoError(t, err)
	// Never pass the cookie itself to an assertion that prints it.
	require.True(t, spdcValidCookie(value), "decrypted value is not a plausible sp_dc cookie")
	t.Logf("profile %q, %d-byte cookie", session.Profile(), len(value))
}
