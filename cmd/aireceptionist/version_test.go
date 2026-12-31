package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{{"version"}, {"--version"}} {
		root := newRootCmd()
		var out strings.Builder
		root.SetOut(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		for _, want := range []string{"aireceptionist ", "commit: ", "built: ", "go: ", "platform: "} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v: output %q missing %q", args, out.String(), want)
			}
		}
	}
	if code, _ := execCLI(t, "version", "extra"); code != 2 {
		t.Errorf("version extra: exit %d, want 2", code)
	}
}

func TestVersionIgnoresBrokenAppConfig(t *testing.T) {
	dir := isolate(t)
	if err := os.WriteFile(dir+"/aireceptionist.yaml", []byte("a: [unclosed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := execCLI(t, "version"); code != 0 {
		t.Errorf("version with invalid app config: exit %d, want 0", code)
	}
}

func TestVersionLdflags(t *testing.T) {
	if os.Getenv("AIREC_VERSION_HELPER") == "1" {
		return
	}
	bin := t.TempDir() + "/aireceptionist"
	pkg := "github.com/apex-nerd-labs/ai-receptionist-go/internal/version"
	ld := "-X " + pkg + ".Version=9.9.9 -X " + pkg + ".Commit=0123abc -X " + pkg + ".Date=2026-12-31T00:00:00Z"
	build := exec.Command("go", "build", "-ldflags", ld, "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, arg := range []string{"version", "--version"} {
		out, err := exec.Command(bin, arg).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", arg, err, out)
		}
		for _, want := range []string{"aireceptionist 9.9.9", "commit: 0123abc", "built: 2026-12-31T00:00:00Z"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s: output %q missing %q", arg, out, want)
			}
		}
	}
}
