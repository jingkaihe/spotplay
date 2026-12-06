package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"spotplay/internal/commands"
)

const fallbackBackoff = 30 * time.Second

type rateLimitError struct {
	until     time.Time
	seconds   int64
	estimated bool
}

func (e *rateLimitError) Error() string {
	detail := ""
	if e.estimated {
		detail = " (local backoff; no usable Retry-After)"
	}
	return fmt.Sprintf("Spotify HTTP 429: API rate limit exceeded; retry after %d seconds%s; "+
		"'spotplay auth status' is offline", e.seconds, detail)
}

func secondsLeft(until, now time.Time) int64 {
	remaining := until.Sub(now)
	if remaining <= 0 {
		return 0
	}
	// Round up without adding to a potentially maximal duration.
	return int64((remaining-1)/time.Second) + 1
}

func parseRateLimit(value string, now time.Time) *rateLimitError {
	value = strings.TrimSpace(value)
	var until time.Time
	estimated := false
	const maxDelaySeconds = math.MaxInt64 / uint64(time.Second)
	seconds, err := strconv.ParseUint(value, 10, 63)
	if err == nil && seconds <= maxDelaySeconds {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(value); err == nil {
		until = date
	} else {
		until = now.Add(fallbackBackoff)
		estimated = true
	}
	return &rateLimitError{until: until, seconds: secondsLeft(until, now), estimated: estimated}
}

// A 429 does not identify its scope, so Web API and Connect commands share the
// same cooldown directory. Separate markers keep concurrent processes from
// overwriting a longer deadline with a shorter one.
func cooldownDir(create bool) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	base := filepath.Join(cache, "spotplay")
	dir := filepath.Join(base, "web-api-backoff")
	for _, path := range []string{base, dir} {
		if create {
			if err := os.MkdirAll(path, 0700); err != nil {
				return "", err
			}
		}
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return "", errors.New("spotplay requires a private directory, not a symlink (chmod 700)")
		}
	}
	return dir, nil
}

func scanCooldown(dir string, now time.Time, prune bool) (time.Time, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, err
	}
	var latest time.Time
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		millis, err := strconv.ParseInt(name, 10, 64)
		if err != nil || millis <= 0 || strconv.FormatInt(millis, 10) != name {
			continue
		}
		deadline := time.UnixMilli(millis)
		if !deadline.After(now) {
			if prune {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if deadline.After(latest) {
			latest = deadline
		}
	}
	return latest, nil
}

// ActiveCooldown returns the latest unexpired deadline, or the zero time if none is active.
func ActiveCooldown(now time.Time) (time.Time, error) {
	dir, err := cooldownDir(false)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return scanCooldown(dir, now, false)
}

func saveCooldown(until, now time.Time) error {
	if !until.After(now) {
		return nil
	}
	dir, err := cooldownDir(true)
	if err != nil {
		return err
	}
	if _, err := scanCooldown(dir, now, true); err != nil {
		return err
	}
	// Round up rather than shortening Spotify's requested interval by a fraction.
	ms := until.UnixMilli()
	if until.After(time.UnixMilli(ms)) {
		ms++
	}
	marker := filepath.Join(dir, strconv.FormatInt(ms, 10))
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// Recheck after each wait: another process may have extended the deadline.
func checkCooldown(ctx context.Context, wait bool, notices io.Writer) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := time.Now()
		until, err := ActiveCooldown(now)
		if err != nil {
			return fmt.Errorf("reading local Web API cooldown: %w", err)
		}
		if !until.After(now) {
			return nil
		}
		seconds := secondsLeft(until, now)
		if !wait {
			return fmt.Errorf("Spotify rate limit: local cooldown active for %d seconds; "+
				"no request sent (see 'spotplay auth status')", seconds)
		}
		fmt.Fprintf(notices, "Spotify rate limit: waiting %d seconds before the next read (Ctrl-C to cancel).\n", seconds)
		timer := time.NewTimer(time.Until(until))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func withRateLimit(
	ctx context.Context, r commands.Request, wait bool, notices io.Writer,
	send func(context.Context, commands.Request) ([]byte, error),
) ([]byte, error) {
	if wait && r.Method != http.MethodGet {
		return nil, errors.New("--wait supports read commands only; " +
			"playback and other writes are never automatically retried")
	}
	for attempt := 1; ; attempt++ {
		if err := checkCooldown(ctx, wait, notices); err != nil {
			return nil, err
		}
		data, err := send(ctx, r)
		var limit *rateLimitError
		if !errors.As(err, &limit) {
			return data, err
		}
		if saveErr := saveCooldown(limit.until, time.Now()); saveErr != nil {
			return nil, fmt.Errorf("%w; could not save local cooldown: %v", err, saveErr)
		}
		if !wait || attempt >= 2 {
			return nil, err
		}
	}
}
