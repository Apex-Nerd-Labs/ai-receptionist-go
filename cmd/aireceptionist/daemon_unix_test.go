//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"
	"testing"
	"time"
)

func startSleeper(t *testing.T, ignoreTerm bool) *exec.Cmd {
	t.Helper()
	var c *exec.Cmd
	if ignoreTerm {
		c = exec.Command("sh", "-c", "trap '' TERM; while :; do sleep 0.2; done")
	} else {
		c = exec.Command("sleep", "60")
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Wait() }() // reap like init does for a detached process
	t.Cleanup(func() { _ = c.Process.Kill() })
	// give sh time to install the trap
	time.Sleep(200 * time.Millisecond)
	return c
}

func TestPIDFileWriteReadAndExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "app.pid")
	rec := selfRecord()
	if rec.start == "" {
		t.Fatal("could not read own start time")
	}
	if err := writePIDFile(path, rec); err != nil {
		t.Fatal(err)
	}
	got, err := readPIDFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != rec {
		t.Errorf("read %+v, want %+v", got, rec)
	}
	if err := writePIDFile(path, rec); err == nil {
		t.Error("second write should fail while the PID file exists")
	}
	if _, st := inspectPID(path); st != pidLive {
		t.Errorf("own process should be live, got %v", st)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".pid-*"))
	if len(matches) != 0 {
		t.Errorf("temp files left: %v", matches)
	}
	removeOwnPIDFile(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("PID file not removed")
	}
}

func TestRemoveOwnPIDFileLeavesOtherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.pid")
	c := startSleeper(t, false)
	pid := c.Process.Pid
	if err := writePIDFile(path, pidRecord{pid: pid, start: processStart(pid)}); err != nil {
		t.Fatal(err)
	}
	removeOwnPIDFile(path)
	if _, err := os.Stat(path); err != nil {
		t.Error("removed a PID file belonging to another process")
	}
}

func TestStalePIDDetection(t *testing.T) {
	dir := t.TempDir()
	// dead process
	c := exec.Command("sleep", "0")
	_ = c.Run()
	dead := filepath.Join(dir, "dead.pid")
	os.WriteFile(dead, []byte(strconv.Itoa(c.Process.Pid)+"\nstart=whatever\n"), 0o644)
	if _, st := inspectPID(dead); st != pidStale {
		t.Errorf("dead pid: %v", st)
	}
	// live process but different start time (PID reuse)
	s := startSleeper(t, false)
	reused := filepath.Join(dir, "reused.pid")
	os.WriteFile(reused, []byte(strconv.Itoa(s.Process.Pid)+"\nstart=Mon Jan  1 00:00:00 2001\n"), 0o644)
	if _, st := inspectPID(reused); st != pidStale {
		t.Errorf("reused pid: %v", st)
	}
	// live matching process
	live := filepath.Join(dir, "live.pid")
	_ = writePIDFile(live, pidRecord{pid: s.Process.Pid, start: processStart(s.Process.Pid)})
	if _, st := inspectPID(live); st != pidLive {
		t.Errorf("live pid: %v", st)
	}
	// garbage
	bad := filepath.Join(dir, "bad.pid")
	os.WriteFile(bad, []byte("not-a-pid\n"), 0o644)
	if _, st := inspectPID(bad); st != pidStale {
		t.Errorf("garbage: %v", st)
	}
	if _, st := inspectPID(filepath.Join(dir, "none.pid")); st != pidNone {
		t.Errorf("missing: %v", st)
	}
}

func stopCmdFor(t *testing.T, pidFile string, args ...string) *cobra.Command {
	t.Helper()
	c := newStopCmd()
	_ = c.Flags().Set("pid-file", pidFile)
	for i := 0; i+1 < len(args); i += 2 {
		_ = c.Flags().Set(args[i], args[i+1])
	}
	return c
}

func TestStopLiveStaleAndForce(t *testing.T) {
	dir := t.TempDir()
	// graceful stop
	s := startSleeper(t, false)
	path := filepath.Join(dir, "a.pid")
	_ = writePIDFile(path, pidRecord{pid: s.Process.Pid, start: processStart(s.Process.Pid)})
	if code := runStop(stopCmdFor(t, path)); code != 0 {
		t.Errorf("stop exit %d", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("PID file left after stop")
	}
	// stale
	stale := filepath.Join(dir, "b.pid")
	os.WriteFile(stale, []byte("999999\n"), 0o644)
	if code := runStop(stopCmdFor(t, stale)); code != 1 {
		t.Errorf("stale stop exit %d", code)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale PID file not cleaned")
	}
	// ignores SIGTERM: timeout without force, then --force
	stubborn := startSleeper(t, true)
	sp := filepath.Join(dir, "c.pid")
	_ = writePIDFile(sp, pidRecord{pid: stubborn.Process.Pid, start: processStart(stubborn.Process.Pid)})
	if code := runStop(stopCmdFor(t, sp, "timeout", "500ms")); code != 1 {
		t.Errorf("timeout stop exit %d", code)
	}
	if err := syscall.Kill(stubborn.Process.Pid, 0); err != nil {
		t.Fatal("process should still run after timeout without --force")
	}
	if code := runStop(stopCmdFor(t, sp, "timeout", "500ms", "force", "true")); code != 0 {
		t.Errorf("force stop exit %d", code)
	}
}

func TestStatusExitCodes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.pid")
	c := newStatusCmd()
	_ = c.Flags().Set("pid-file", path)
	if code := runStatus(c); code != 1 {
		t.Errorf("status without pid file exit %d", code)
	}
	s := startSleeper(t, false)
	_ = writePIDFile(path, pidRecord{pid: s.Process.Pid, start: processStart(s.Process.Pid)})
	if code := runStatus(c); code != 0 {
		t.Errorf("status running exit %d", code)
	}
}
