// Package health maintains a heartbeat file that shows the worker is running
// and registered with LiveKit. "aireceptionist health" checks it, which is what
// the Docker HEALTHCHECK and Compose healthcheck run.
package health

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DefaultFile is used when AIRECEPTIONIST_HEALTH_FILE is not set.
const DefaultFile = "runtime/aireceptionist.health"

// DefaultMaxAge is how old the heartbeat may be before the worker is
// considered unhealthy. The worker refreshes it every Interval while registered.
const DefaultMaxAge = 45 * time.Second

// Interval is how often the worker refreshes the heartbeat file.
const Interval = 10 * time.Second

// File returns the heartbeat file path from AIRECEPTIONIST_HEALTH_FILE or the default.
func File() string {
	if v := os.Getenv("AIRECEPTIONIST_HEALTH_FILE"); v != "" {
		return v
	}
	return DefaultFile
}

// Touch creates or updates the heartbeat file with the current time.
func Touch(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	now := time.Now()
	err = os.Chtimes(path, now, now)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Remove deletes the heartbeat file if it exists.
func Remove(path string) {
	_ = os.Remove(path)
}

// Check reports whether the heartbeat file exists and was updated within maxAge.
func Check(path string, maxAge time.Duration, now time.Time) error {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("unhealthy: no heartbeat file %s (worker not running or not registered with LiveKit)", path)
		}
		return fmt.Errorf("unhealthy: %w", err)
	}
	age := now.Sub(st.ModTime())
	if age > maxAge {
		return fmt.Errorf("unhealthy: heartbeat file %s last updated %s ago (limit %s)", path, age.Round(time.Second), maxAge)
	}
	return nil
}
