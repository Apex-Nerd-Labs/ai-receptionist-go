//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const detachedEnv = "AIRECEPTIONIST_DETACHED_CHILD"

// pidRecord is the content of the PID file.
type pidRecord struct {
	pid   int
	start string // process start time, guards against PID reuse
	exe   string
}

func writePIDFile(path string, rec pidRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pid-*")
	if err != nil {
		return err
	}
	data := fmt.Sprintf("%d\nstart=%s\nexe=%s\n", rec.pid, rec.start, rec.exe)
	_, werr := tmp.WriteString(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	// link fails if the PID file already exists, so two starts cannot both win.
	if err := os.Link(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	os.Remove(tmp.Name())
	return nil
}

func readPIDFile(path string) (pidRecord, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return pidRecord{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || pid <= 0 {
		return pidRecord{}, fmt.Errorf("invalid PID file %s", path)
	}
	rec := pidRecord{pid: pid}
	for _, l := range lines[1:] {
		if k, v, ok := strings.Cut(l, "="); ok {
			switch k {
			case "start":
				rec.start = v
			case "exe":
				rec.exe = v
			}
		}
	}
	return rec, nil
}

// processStart returns the start time of pid as reported by ps, or "" if the
// process does not exist. ps works the same on macOS and Linux.
func processStart(pid int) string {
	out, err := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

func processCommand(pid int) string {
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
		return exe
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// processAlive reports whether pid exists (and is not a zombie we can see).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

type pidState int

const (
	pidNone pidState = iota
	pidStale
	pidLive
)

// inspectPID checks the PID file. A record is live only if the process exists
// and its start time matches the recorded one (PID reuse guard).
func inspectPID(path string) (pidRecord, pidState) {
	rec, err := readPIDFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return rec, pidNone
		}
		return rec, pidStale
	}
	if !processAlive(rec.pid) {
		return rec, pidStale
	}
	start := processStart(rec.pid)
	if start == "" {
		return rec, pidStale
	}
	if rec.start != "" && start != rec.start {
		return rec, pidStale
	}
	if rec.start == "" && rec.exe != "" {
		if cmd := processCommand(rec.pid); cmd != "" && filepath.Base(cmd) != filepath.Base(rec.exe) {
			return rec, pidStale
		}
	}
	return rec, pidLive
}

func selfRecord() pidRecord {
	exe, _ := os.Executable()
	pid := os.Getpid()
	return pidRecord{pid: pid, start: processStart(pid), exe: exe}
}

// removeOwnPIDFile removes the PID file if it still names this process.
func removeOwnPIDFile(path string) {
	rec, err := readPIDFile(path)
	if err == nil && rec.pid == os.Getpid() {
		os.Remove(path)
	}
}

func pidPath(cmd *cobra.Command) string {
	return absPath(str(cmd.Flags(), setPIDFile, defaultPIDFile))
}

func logPath(cmd *cobra.Command) string {
	return absPath(str(cmd.Flags(), setLogFile, defaultLogFile))
}

// runDetach starts this binary again in a new session and returns once the
// child has written its PID file.
func runDetach(cmd *cobra.Command) int {
	pidFile, logFile := pidPath(cmd), logPath(cmd)
	if rec, st := inspectPID(pidFile); st == pidLive {
		fmt.Fprintf(os.Stderr, "already running: pid %d (PID file %s)\n", rec.pid, pidFile)
		return 1
	} else if st == pidStale {
		fmt.Fprintf(os.Stderr, "removing stale PID file %s\n", pidFile)
		os.Remove(pidFile)
	}
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	logf, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer logf.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer devnull.Close()
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	args := append([]string{}, os.Args[1:]...)
	child := exec.Command(exe, args...)
	child.Stdin = devnull
	child.Stdout = logf
	child.Stderr = logf
	child.Env = append(os.Environ(), detachedEnv+"=1", detachedPIDEnv+"="+pidFile)
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "failed to start background process:", err)
		return 1
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			code := 1
			var ee *exec.ExitError
			if errors.As(err, &ee) && ee.ExitCode() > 0 {
				code = ee.ExitCode()
			}
			fmt.Fprintf(os.Stderr, "background process exited during startup (exit %d); see log %s\n", code, logFile)
			return code
		default:
		}
		if rec, st := inspectPID(pidFile); st == pidLive && rec.pid == child.Process.Pid {
			fmt.Printf("started aireceptionist in background: pid %d\nlog: %s\npid file: %s\n", rec.pid, logFile, pidFile)
			return 0
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Fprintf(os.Stderr, "background process pid %d did not confirm startup; see log %s\n", child.Process.Pid, logFile)
	return 1
}

const detachedPIDEnv = "AIRECEPTIONIST_DETACHED_PID_FILE"

// claimDetachedPID is called by the detached child. It writes the PID file.
func claimDetachedPID() (string, error) {
	path := os.Getenv(detachedPIDEnv)
	if path == "" {
		return "", nil
	}
	if err := writePIDFile(path, selfRecord()); err != nil {
		return "", err
	}
	return path, nil
}

func newStopCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "stop",
		Short:   "Stop a background server started with serve --detach",
		Example: "  aireceptionist stop\n  aireceptionist stop --timeout 60s\n  aireceptionist stop --force",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runStop(cmd))
		},
	}
	c.Flags().String("pid-file", defaultPIDFile, "PID file (env AIRECEPTIONIST_PID_FILE)")
	c.Flags().String("log-file", defaultLogFile, "log file, shown in output (env AIRECEPTIONIST_LOG_FILE)")
	c.Flags().Duration("timeout", 30*time.Second, "how long to wait for a graceful shutdown")
	c.Flags().Bool("force", false, "send SIGKILL if the server is still running after --timeout")
	return c
}

func runStop(cmd *cobra.Command) int {
	pidFile := pidPath(cmd)
	timeout, _ := cmd.Flags().GetDuration("timeout")
	force, _ := cmd.Flags().GetBool("force")
	rec, st := inspectPID(pidFile)
	switch st {
	case pidNone:
		fmt.Printf("not running (no PID file %s)\n", pidFile)
		return 1
	case pidStale:
		os.Remove(pidFile)
		fmt.Printf("not running (removed stale PID file %s)\n", pidFile)
		return 1
	}
	if err := syscall.Kill(rec.pid, syscall.SIGTERM); err != nil {
		fmt.Fprintln(os.Stderr, "failed to signal process:", err)
		return 1
	}
	if waitExit(rec, timeout) {
		os.Remove(pidFile)
		fmt.Printf("stopped pid %d\n", rec.pid)
		return 0
	}
	if !force {
		fmt.Fprintf(os.Stderr, "pid %d still running after %s; re-run with --force to send SIGKILL\n", rec.pid, timeout)
		return 1
	}
	if _, st := inspectPID(pidFile); st == pidLive {
		_ = syscall.Kill(rec.pid, syscall.SIGKILL)
	}
	if waitExit(rec, 5*time.Second) {
		os.Remove(pidFile)
		fmt.Printf("killed pid %d\n", rec.pid)
		return 0
	}
	fmt.Fprintf(os.Stderr, "pid %d did not exit after SIGKILL\n", rec.pid)
	return 1
}

func waitExit(rec pidRecord, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !processAlive(rec.pid) || (rec.start != "" && processStart(rec.pid) != rec.start) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func newStatusCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "status",
		Short: "Show whether a background server is running",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runStatus(cmd))
		},
	}
	c.Flags().String("pid-file", defaultPIDFile, "PID file (env AIRECEPTIONIST_PID_FILE)")
	c.Flags().String("log-file", defaultLogFile, "log file (env AIRECEPTIONIST_LOG_FILE)")
	return c
}

func processUptime(pid int) string {
	out, err := exec.Command("ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func runStatus(cmd *cobra.Command) int {
	pidFile, logFile := pidPath(cmd), logPath(cmd)
	rec, st := inspectPID(pidFile)
	if st == pidLive {
		msg := fmt.Sprintf("running: pid %d", rec.pid)
		if up := processUptime(rec.pid); up != "" {
			msg += ", uptime " + up
		}
		fmt.Println(msg)
		fmt.Printf("log: %s\npid file: %s\n", logFile, pidFile)
		return 0
	}
	if st == pidStale {
		fmt.Printf("not running (stale PID file %s)\n", pidFile)
	} else {
		fmt.Println("not running")
	}
	fmt.Printf("log: %s\npid file: %s\n", logFile, pidFile)
	return 1
}
