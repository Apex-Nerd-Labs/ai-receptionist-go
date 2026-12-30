package retention

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepDirectory(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.json")
	fresh := filepath.Join(dir, "fresh.json")
	_ = os.WriteFile(old, []byte("{}"), 0o644)
	_ = os.WriteFile(fresh, []byte("{}"), 0o644)
	now := time.Now()
	past := now.Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(old, past, past)

	removed, err := SweepDirectory(dir, 0, false, now)
	if err != nil || len(removed) != 0 {
		t.Fatalf("days 0 must keep all: %v %v", removed, err)
	}
	removed, _ = SweepDirectory(dir, 5, true, now)
	if len(removed) != 1 {
		t.Fatalf("dry run: %v", removed)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("dry run deleted file")
	}
	removed, _ = SweepDirectory(dir, 5, false, now)
	if len(removed) != 1 {
		t.Fatalf("sweep: %v", removed)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old file not deleted")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh file deleted")
	}
	if r, err := SweepDirectory(filepath.Join(dir, "missing"), 5, false, now); err != nil || len(r) != 0 {
		t.Fatalf("missing dir: %v %v", r, err)
	}
}
