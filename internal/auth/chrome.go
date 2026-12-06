// Package auth: importing the sp_dc cookie from the local Google Chrome on macOS.
package auth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// ErrNoBrowserCookie reports that Chrome holds no importable sp_dc cookie,
// including on platforms where the import is unsupported.
var ErrNoBrowserCookie = errors.New("no sp_dc cookie found in Google Chrome")

const (
	chromeKeychainItem = "Chrome Safe Storage"
	chromeSalt         = "saltysalt"
	chromeIterations   = 1003
	chromeQuery        = "SELECT creation_utc, host_key, encrypted_value FROM cookies " +
		"WHERE name = 'sp_dc' AND host_key IN ('.spotify.com', 'spotify.com', " +
		"'.open.spotify.com', 'open.spotify.com') ORDER BY creation_utc DESC LIMIT 1"
)

// ChromeSession is an sp_dc cookie located in Chrome's cookie store but not
// yet decrypted. Decrypting needs Chrome's macOS Keychain key, which can
// trigger a system prompt, so it happens only after the user confirms.
type ChromeSession struct {
	profile string
	hits    []chromeHit
}

type chromeHit struct {
	profile   string
	host      string
	encrypted []byte
	creation  int64
}

// FindChromeSPDC locates the freshest sp_dc cookie Google Chrome has stored
// for spotify.com, without touching the Keychain or decrypting anything. It
// reads a private copy of Chrome's cookie database; Chrome itself is never
// modified.
func FindChromeSPDC(ctx context.Context) (*ChromeSession, error) {
	if runtime.GOOS != "darwin" {
		return nil, ErrNoBrowserCookie
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, ErrNoBrowserCookie
	}
	return findChromeSessionIn(ctx, filepath.Join(base, "Google", "Chrome"))
}

func findChromeSessionIn(ctx context.Context, root string) (*ChromeSession, error) {
	var hits []chromeHit
	var firstErr error
	for _, name := range chromeProfiles(root) {
		creation, host, encrypted, err := chromeReadCookie(ctx, filepath.Join(root, name))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue // One damaged profile must not hide another profile's cookie.
		}
		if encrypted == nil {
			continue // This profile has no Spotify cookie.
		}
		hits = append(hits, chromeHit{profile: name, host: host, encrypted: encrypted, creation: creation})
	}
	if len(hits) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, ErrNoBrowserCookie
	}
	slices.SortStableFunc(hits, func(a, b chromeHit) int { return cmp.Compare(b.creation, a.creation) })
	return &ChromeSession{profile: hits[0].profile, hits: hits}, nil
}

// Profile names the Chrome profile the cookie was found in.
func (s *ChromeSession) Profile() string {
	if s == nil {
		return ""
	}
	return s.profile
}

// Decrypt returns the cookie value. It reads the Chrome Safe Storage key from
// the macOS Keychain (which may prompt) and must only run after the user has
// confirmed the import. The value is never logged by this package.
func (s *ChromeSession) Decrypt(ctx context.Context) (string, error) {
	if s == nil {
		return "", errors.New("no Chrome session to decrypt")
	}
	key, err := chromeCookieKey(ctx)
	if err != nil {
		return "", err
	}
	for _, hit := range s.hits {
		value, err := chromeDecrypt(hit.encrypted, key, hit.host)
		if err == nil && spdcValidCookie(value) {
			return value, nil
		}
	}
	return "", errors.New("found an sp_dc cookie in Chrome but could not decrypt it; " +
		"copy the cookie value manually instead")
}

// chromeProfiles lists profile directories that hold a cookie database, in
// preference order: Default, then Profile 1..N, then anything else.
func chromeProfiles(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		for _, candidate := range []string{"Network/Cookies", "Cookies"} {
			info, err := os.Stat(filepath.Join(root, entry.Name(), candidate))
			if err == nil && info.Mode().IsRegular() {
				names = append(names, entry.Name())
				break
			}
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		rank := func(name string) int {
			switch {
			case name == "Default":
				return 0
			case strings.HasPrefix(name, "Profile "):
				return 1
			default:
				return 2
			}
		}
		if r := rank(a) - rank(b); r != 0 {
			return r
		}
		if na, errA := strconv.Atoi(strings.TrimPrefix(a, "Profile ")); errA == nil {
			if nb, errB := strconv.Atoi(strings.TrimPrefix(b, "Profile ")); errB == nil && na != nb {
				return na - nb
			}
		}
		return strings.Compare(a, b)
	})
	return names
}

// chromeCopyCookieDB snapshots one profile's cookie database into a private
// temporary folder and returns its path. Copying the journal and WAL files
// keeps the snapshot readable while Chrome is running; they appear and
// disappear at any moment. The caller removes the directory.
func chromeCopyCookieDB(profileDir string) (string, error) {
	source := ""
	for _, candidate := range []string{"Network/Cookies", "Cookies"} {
		info, err := os.Stat(filepath.Join(profileDir, candidate))
		if err == nil && info.Mode().IsRegular() {
			source = filepath.Join(profileDir, candidate)
			break
		}
	}
	if source == "" {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "spotplay-chrome-*")
	if err != nil {
		return "", err
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		data, err := os.ReadFile(source + suffix)
		if err != nil {
			if suffix == "" {
				_ = os.RemoveAll(dir)
				return "", fmt.Errorf("could not copy Chrome's cookie database: %w", err)
			}
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "Cookies"+suffix), data, 0600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// chromeReadCookie reads the sp_dc row from a private copy of one profile's
// cookie database. A nil encrypted value with a nil error means the profile
// has no Spotify cookie.
func chromeReadCookie(ctx context.Context, profileDir string) (int64, string, []byte, error) {
	dir, err := chromeCopyCookieDB(profileDir)
	if err != nil {
		return 0, "", nil, err
	}
	defer os.RemoveAll(dir)
	if dir == "" {
		return 0, "", nil, nil
	}
	// modernc.org/sqlite is pure Go, so no CGo and no reliance on a system
	// sqlite3 binary. Read-only intent via the immutable snapshot.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "Cookies")+"?mode=ro&immutable=1")
	if err != nil {
		return 0, "", nil, errors.New("could not open Chrome's cookie database copy")
	}
	defer db.Close()
	var creation sql.NullInt64
	var host string
	var encrypted []byte
	err = db.QueryRowContext(ctx, chromeQuery).Scan(&creation, &host, &encrypted)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, "", nil, nil
	case err != nil:
		return 0, "", nil, errors.New("could not read Chrome's cookie database copy")
	case host == "" || len(encrypted) == 0:
		return 0, "", nil, errors.New("unexpected row in Chrome's cookie database")
	}
	return creation.Int64, host, encrypted, nil
}

// chromeCookieKey derives Chrome's cookie encryption key from the macOS
// Keychain. The passphrase is used in memory only and never logged.
func chromeCookieKey(ctx context.Context) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "security", "find-generic-password",
		"-w", "-s", chromeKeychainItem).Output()
	if err != nil {
		return nil, fmt.Errorf("could not read the %q key from the macOS Keychain: %s",
			chromeKeychainItem, chromeReason(err))
	}
	passphrase := bytes.TrimRight(out, "\r\n")
	if len(passphrase) == 0 {
		return nil, fmt.Errorf("the %q key in the macOS Keychain is empty", chromeKeychainItem)
	}
	return chromeDeriveKey(passphrase)
}

func chromeDeriveKey(passphrase []byte) ([]byte, error) {
	return pbkdf2.Key(sha1.New, string(passphrase), []byte(chromeSalt), chromeIterations, 16)
}

// chromeDecrypt undoes Chrome's macOS cookie encryption: the "v10" OSCrypt
// prefix, AES-128-CBC with a fixed IV, PKCS#7 padding, and optionally a
// SHA-256 of the cookie host bound to the plaintext.
func chromeDecrypt(encrypted, key []byte, hostKey string) (string, error) {
	if len(encrypted) < 3 || string(encrypted[:3]) != "v10" {
		return "", errors.New("unsupported Chrome cookie encryption")
	}
	body := encrypted[3:]
	if len(body) == 0 || len(body)%aes.BlockSize != 0 {
		return "", errors.New("truncated Chrome cookie")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", errors.New("invalid Chrome cookie key")
	}
	plain := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(plain, body)
	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(plain) {
		return "", errors.New("Chrome cookie did not decrypt cleanly")
	}
	plain = plain[:len(plain)-pad]
	// Newer Chrome binds the plaintext to the cookie host with its SHA-256.
	if digest := sha256.Sum256([]byte(hostKey)); len(plain) > sha256.Size {
		if bytes.Equal(plain[:sha256.Size], digest[:]) {
			plain = plain[sha256.Size:]
		} else if bytes.Equal(plain[len(plain)-sha256.Size:], digest[:]) {
			plain = plain[:len(plain)-sha256.Size]
		}
	}
	if !utf8.Valid(plain) {
		return "", errors.New("Chrome cookie did not decrypt to text")
	}
	return string(plain), nil
}

// chromeReason renders a command failure as one short, control-free line for
// display. It never includes keychain passphrases or cookie values.
func chromeReason(err error) string {
	var exit *exec.ExitError
	detail := ""
	switch {
	case errors.As(err, &exit) && len(exit.Stderr) > 0:
		detail = string(exit.Stderr)
	case errors.Is(err, exec.ErrNotFound):
		return "the command is not available"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		detail = err.Error()
	}
	detail, _, _ = strings.Cut(detail, "\n")
	detail = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		return r
	}, detail))
	if len(detail) > 160 {
		detail = detail[:160]
	}
	if detail == "" {
		return "unknown failure"
	}
	return detail
}
