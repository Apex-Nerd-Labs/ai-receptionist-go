package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/health"
)

func TestHealthCommand(t *testing.T) {
	dir := isolate(t)
	path := filepath.Join(dir, "runtime", "aireceptionist.health")
	if code, _ := execCLI(t, "health"); code != 1 {
		t.Errorf("no heartbeat: exit %d, want 1", code)
	}
	if err := health.Touch(path); err != nil {
		t.Fatal(err)
	}
	if code, _ := execCLI(t, "health"); code != 0 {
		t.Errorf("fresh heartbeat: exit %d, want 0", code)
	}
	old := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if code, _ := execCLI(t, "health"); code != 1 {
		t.Errorf("stale heartbeat: exit %d, want 1", code)
	}
	if code, _ := execCLI(t, "health", "--max-age", "10m"); code != 0 {
		t.Errorf("stale heartbeat with --max-age 10m: exit %d, want 0", code)
	}
	other := filepath.Join(dir, "other.health")
	if code, _ := execCLI(t, "health", "--health-file", other); code != 1 {
		t.Errorf("missing --health-file: exit %d, want 1", code)
	}
	if err := health.Touch(other); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIRECEPTIONIST_HEALTH_FILE", other)
	if code, _ := execCLI(t, "health"); code != 0 {
		t.Errorf("AIRECEPTIONIST_HEALTH_FILE: exit %d, want 0", code)
	}
}
