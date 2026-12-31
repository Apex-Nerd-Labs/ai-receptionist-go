package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// isolate runs in a temp working directory with app-setting env vars cleared.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	for _, s := range allSettings {
		if _, ok := os.LookupEnv(s.env); ok {
			t.Setenv(s.env, "")
			os.Unsetenv(s.env)
		}
	}
	current = &app{v: viper.New()}
	return dir
}

func execCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	// Commands print to the real stdout; only exit codes are asserted here.
	return run(args), ""
}

func findCmd(t *testing.T, path ...string) *cobra.Command {
	t.Helper()
	c := newRootCmd()
	for _, name := range path {
		var next *cobra.Command
		for _, sub := range c.Commands() {
			if sub.Name() == name {
				next = sub
			}
		}
		if next == nil {
			t.Fatalf("command %v not found", path)
		}
		c = next
	}
	return c
}

func TestCommandWiring(t *testing.T) {
	root := newRootCmd()
	want := map[string][]string{
		"serve":       {"config-dir", "detach", "pid-file", "log-file"},
		"demo":        {"scenario", "out", "v"},
		"tools":       nil,
		"model-check": {"business", "config-dir", "status"},
		"stop":        {"pid-file", "log-file", "timeout", "force"},
		"status":      {"pid-file", "log-file"},
	}
	for name, flags := range want {
		c := findCmd(t, name)
		for _, f := range flags {
			if c.Flags().Lookup(f) == nil {
				t.Errorf("%s: missing --%s", name, f)
			}
		}
	}
	for _, p := range [][]string{{"config", "check"}, {"retention", "sweep"}, {"messages", "list-failures"}, {"booking", "setup"}, {"completion"}} {
		findCmd(t, p...)
	}
	for _, f := range []string{"dry-run", "business", "config-dir"} {
		if findCmd(t, "retention", "sweep").Flags().Lookup(f) == nil {
			t.Errorf("retention sweep missing --%s", f)
		}
	}
	for _, f := range []string{"no-browser", "config-dir", "secrets-dir"} {
		if findCmd(t, "booking", "setup").Flags().Lookup(f) == nil {
			t.Errorf("booking setup missing --%s", f)
		}
	}
	for _, f := range []string{"tui", "config"} {
		if root.PersistentFlags().Lookup(f) == nil {
			t.Errorf("root missing --%s", f)
		}
	}
	if root.PersistentFlags().Lookup("plain") != nil || root.PersistentFlags().Lookup("no-tui") != nil {
		t.Error("--plain/--no-tui should not exist")
	}
	if f := findCmd(t, "serve").Flags().ShorthandLookup("d"); f == nil || f.Name != "detach" {
		t.Error("serve -d should be --detach")
	}
	serve := findCmd(t, "serve")
	if !serve.HasAlias("start") || !serve.HasAlias("dev") {
		t.Error("serve aliases start/dev missing")
	}
}

func TestHelpAndUsageExitCodes(t *testing.T) {
	isolate(t)
	cases := []struct {
		args []string
		code int
	}{
		{nil, 2},
		{[]string{"--help"}, 0},
		{[]string{"-h"}, 0},
		{[]string{"help"}, 0},
		{[]string{"demo", "--help"}, 0},
		{[]string{"booking", "setup", "--help"}, 0},
		{[]string{"bogus"}, 2},
		{[]string{"demo", "--bogus"}, 2},
		{[]string{"--plain"}, 2},
		{[]string{"booking"}, 2},
		{[]string{"booking", "setup"}, 2},
		{[]string{"completion", "bash"}, 0},
	}
	for _, c := range cases {
		if code, _ := execCLI(t, c.args...); code != c.code {
			t.Errorf("%v: exit %d, want %d", c.args, code, c.code)
		}
	}
}

func TestDemoAndConfigExitCodes(t *testing.T) {
	chdirRoot(t)
	t.Setenv("EXAMPLE_RESEND_API_KEY", "placeholder")
	if code := run([]string{"demo", "--scenario", "booking", "--out", t.TempDir()}); code != 0 {
		t.Errorf("demo exit %d", code)
	}
	if code := run([]string{"demo", "--scenario", "nope"}); code != 2 {
		t.Errorf("unknown scenario exit %d", code)
	}
	if code := run([]string{"config", "check"}); code != 0 {
		t.Errorf("config check exit %d", code)
	}
	if code := run([]string{"config", "check", "does-not-exist.yaml"}); code != 1 {
		t.Errorf("bad config exit %d", code)
	}
	if code := run([]string{"--tui", "config", "check", "does-not-exist.yaml"}); code != 1 {
		t.Errorf("bad config --tui exit %d", code)
	}
}

func TestConfigPrecedence(t *testing.T) {
	dir := isolate(t)
	flags := pflag.NewFlagSet("t", pflag.ContinueOnError)
	flags.String("config-dir", defaultConfigDir, "")
	flags.Bool("tui", false, "")

	// defaults
	if got := str(flags, setConfigDir, defaultConfigDir); got != defaultConfigDir {
		t.Errorf("default: %q", got)
	}
	if boolean(flags, setTUI, false) {
		t.Error("tui default should be false")
	}

	// file
	cfg := filepath.Join(dir, "app.yaml")
	os.WriteFile(cfg, []byte("config_dir: from-file\ntui: true\npid_file: file.pid\n"), 0o600)
	if err := loadAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if got := str(flags, setConfigDir, defaultConfigDir); got != "from-file" {
		t.Errorf("file: %q", got)
	}
	if !boolean(flags, setTUI, false) {
		t.Error("file tui: true not applied")
	}
	if got := str(flags, setPIDFile, defaultPIDFile); got != "file.pid" {
		t.Errorf("file pid: %q", got)
	}

	// .env beats file
	os.WriteFile(".env", []byte("AIRECEPTIONIST_CONFIG_DIR=from-dotenv\nAIRECEPTIONIST_TUI=false\n"), 0o600)
	loadDotenv(".env")
	t.Cleanup(func() { os.Unsetenv("AIRECEPTIONIST_CONFIG_DIR"); os.Unsetenv("AIRECEPTIONIST_TUI") })
	if got := str(flags, setConfigDir, defaultConfigDir); got != "from-dotenv" {
		t.Errorf(".env: %q", got)
	}
	if boolean(flags, setTUI, false) {
		t.Error(".env should override file tui")
	}

	// environment beats .env (dotenv does not override) and file
	t.Setenv("AIRECEPTIONIST_CONFIG_DIR", "from-env")
	loadDotenv(".env")
	if got := str(flags, setConfigDir, defaultConfigDir); got != "from-env" {
		t.Errorf("env: %q", got)
	}
	t.Setenv("AIRECEPTIONIST_TUI", "1")
	if !boolean(flags, setTUI, false) {
		t.Error("env tui not applied")
	}

	// flags beat everything
	_ = flags.Parse([]string{"--config-dir", "from-flag", "--tui=false"})
	if got := str(flags, setConfigDir, defaultConfigDir); got != "from-flag" {
		t.Errorf("flag: %q", got)
	}
	if boolean(flags, setTUI, false) {
		t.Error("--tui=false should override env")
	}
}

func TestDotenvDoesNotOverrideEnv(t *testing.T) {
	isolate(t)
	t.Setenv("AIRECEPTIONIST_LOG_FILE", "real.log")
	os.WriteFile(".env", []byte("AIRECEPTIONIST_LOG_FILE=dotenv.log\n"), 0o600)
	loadDotenv(".env")
	if got := str(nil, setLogFile, defaultLogFile); got != "real.log" {
		t.Errorf("got %q", got)
	}
}

func TestAutoAppConfigFileAndBusinessSelection(t *testing.T) {
	dir := isolate(t)
	os.MkdirAll("configs/businesses", 0o755)
	os.WriteFile("configs/businesses/a.yaml", []byte("business:\n  name: A\n"), 0o600)
	os.WriteFile("configs/businesses/b.yaml", []byte("business:\n  name: B\n"), 0o600)
	// no file: first YAML alphabetically
	if err := loadAppConfig(""); err != nil {
		t.Fatal(err)
	}
	applyFileEnv()
	if _, path, _ := selectConfig(defaultConfigDir, ""); filepath.Base(path) != "a.yaml" {
		t.Fatalf("default selection: %s", path)
	}
	// file sets receptionist_config
	os.WriteFile(defaultAppConfigFile, []byte("receptionist_config: b\n"), 0o600)
	if err := loadAppConfig(""); err != nil {
		t.Fatal(err)
	}
	applyFileEnv()
	t.Cleanup(func() { os.Unsetenv("RECEPTIONIST_CONFIG") })
	if _, path, _ := selectConfig(defaultConfigDir, ""); filepath.Base(path) != "b.yaml" {
		t.Fatalf("file selection: %s", path)
	}
	// env beats file
	t.Setenv("RECEPTIONIST_CONFIG", "a")
	if _, path, _ := selectConfig(defaultConfigDir, ""); filepath.Base(path) != "a.yaml" {
		t.Fatalf("env selection: %s", path)
	}
	// job metadata beats env
	if _, path, _ := selectConfig(defaultConfigDir, `{"config":"b"}`); filepath.Base(path) != "b.yaml" {
		t.Fatalf("metadata selection: %s", path)
	}
	_ = dir
}

func TestExplicitConfigFileMissing(t *testing.T) {
	isolate(t)
	if code := run([]string{"--config", "missing.yaml", "tools"}); code != 2 {
		t.Errorf("missing --config exit %d", code)
	}
}

func TestTUISelection(t *testing.T) {
	isolate(t)
	root := newRootCmd()
	demo, _, _ := root.Find([]string{"demo"})
	// go test stdout is not a terminal
	if stdoutIsTTY() {
		t.Skip("stdout is a terminal")
	}
	if useTUI(demo) {
		t.Error("TUI must be off by default")
	}
	_ = root.PersistentFlags().Set("tui", "true")
	if useTUI(demo) {
		t.Error("TUI must fall back to plain without a terminal")
	}
	if !tuiRequested(demo) {
		t.Error("--tui not seen")
	}
	t.Setenv("NO_COLOR", "1")
	if colorEnabled() {
		t.Error("NO_COLOR should disable color")
	}
	var buf bytes.Buffer
	_ = buf
	_ = strings.TrimSpace
}
