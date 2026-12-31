package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDemoHelperProcess runs the real CLI entry point in a subprocess.
func TestDemoHelperProcess(t *testing.T) {
	raw := os.Getenv("AIRECEPTIONIST_TEST_DEMO_ARGS")
	if raw == "" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(run(args))
}

func runDemoProcess(t *testing.T, wd string, args ...string) (int, string) {
	t.Helper()
	raw, err := json.Marshal(append([]string{"demo"}, args...))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDemoHelperProcess$")
	cmd.Dir = wd
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "AIRECEPTIONIST_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "AIRECEPTIONIST_TEST_DEMO_ARGS="+string(raw))
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), string(out)
	}
	t.Fatal(err)
	return -1, ""
}

func TestDemoFromEmptyWorkingDirectory(t *testing.T) {
	wd := t.TempDir()
	outDir := filepath.Join(t.TempDir(), "out")
	code, out := runDemoProcess(t, wd, "--out", outDir)
	if code != 0 {
		t.Fatalf("demo exit %d:\n%s", code, out)
	}
	passed := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "PASS" {
			passed[fields[1]] = true
		}
	}
	for _, name := range []string{"message", "faq-transfer", "dtmf-menu", "intake-keypad-packet", "booking"} {
		if !passed[name] {
			t.Errorf("scenario %s did not pass:\n%s", name, out)
		}
	}
	entries, err := os.ReadDir(wd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("demo wrote files to the working directory: %v", entries)
	}
}

func TestDemoConfigDirOverride(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wd := t.TempDir()
	dir := t.TempDir()
	file := filepath.Join(dir, "example-dental.yaml")
	call := func(configDir string) (int, string) {
		return runDemoProcess(t, wd, "--scenario", "faq-transfer", "--out", t.TempDir(), "--config-dir", configDir)
	}

	if code, out := call(dir); code != 1 || !strings.Contains(out, "read config example-dental.yaml") {
		t.Fatalf("missing override file: exit %d:\n%s", code, out)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := call(dir); code != 0 || !strings.Contains(out, "PASS") {
		t.Fatalf("valid override: exit %d:\n%s", code, out)
	}

	invalid := []struct {
		name string
		data string
		want string
	}{
		{"syntax", "business: [\n", "yaml parse error"},
		{"validation", "business:\n  name: A\n", "business.name, business.type and business.timezone are required"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out := call(dir)
			if code != 1 || !strings.Contains(out, tc.want) || strings.Contains(out, "PASS") {
				t.Fatalf("invalid override: exit %d:\n%s", code, out)
			}
		})
	}
	if code, out := call(""); code != 2 {
		t.Fatalf("empty override: exit %d:\n%s", code, out)
	}
}
