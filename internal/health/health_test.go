package health

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTouchAndCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime", "hb")
	if err := Check(path, DefaultMaxAge, time.Now()); err == nil {
		t.Fatal("missing file should be unhealthy")
	}
	if err := Touch(path); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, DefaultMaxAge, time.Now()); err != nil {
		t.Fatalf("fresh heartbeat: %v", err)
	}
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, DefaultMaxAge, time.Now()); err == nil {
		t.Fatal("stale heartbeat should be unhealthy")
	}
	if err := Touch(path); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, DefaultMaxAge, time.Now()); err != nil {
		t.Fatalf("refreshed heartbeat: %v", err)
	}
	Remove(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("Remove should delete the file")
	}
	Remove(path) // idempotent
}

func TestFileFromEnv(t *testing.T) {
	t.Setenv("AIRECEPTIONIST_HEALTH_FILE", "")
	if File() != DefaultFile {
		t.Errorf("default: %s", File())
	}
	t.Setenv("AIRECEPTIONIST_HEALTH_FILE", "/tmp/x.health")
	if File() != "/tmp/x.health" {
		t.Errorf("env: %s", File())
	}
}
