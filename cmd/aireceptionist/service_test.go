package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type serviceFixture struct {
	dir, home string
	calls     []string
	loaded    bool
	euid      int
	out       bytes.Buffer
}

func newServiceFixture(t *testing.T, goos string) *serviceFixture {
	t.Helper()
	f := &serviceFixture{dir: isolate(t), euid: 501}
	f.home = filepath.Join(f.dir, "home")
	if err := os.Mkdir(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)
	old := currentServiceHost
	currentServiceHost = serviceHost{
		goos: goos,
		home: func() (string, error) { return f.home, nil },
		exe:  func() (string, error) { return filepath.Join(f.dir, "bin", "aireceptionist"), nil },
		euid: func() int { return f.euid },
		run: func(name string, args ...string) (string, error) {
			line := shellJoin(append([]string{name}, args...)...)
			f.calls = append(f.calls, line)
			if name == "launchctl" {
				switch args[0] {
				case "print":
					if f.loaded {
						return "", nil
					}
					return "", errors.New("not found")
				case "bootstrap":
					f.loaded = true
				case "bootout":
					f.loaded = false
				}
			}
			if name == "systemctl" {
				for _, a := range args {
					if a == "is-active" {
						if f.loaded {
							return "active", nil
						}
						return "inactive", errors.New("inactive")
					}
				}
			}
			return "", nil
		},
		sysDir: filepath.Join(f.dir, "etc-systemd"),
	}
	t.Cleanup(func() { currentServiceHost = old })
	return f
}

func (f *serviceFixture) cli(t *testing.T, args ...string) (int, string) {
	t.Helper()
	f.out.Reset()
	root := newRootCmd()
	root.SetOut(&f.out)
	root.SetErr(&f.out)
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		return 0, f.out.String()
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code, f.out.String() + ee.msg
	}
	return 2, f.out.String() + err.Error()
}

func goldenService() serviceSpec {
	return serviceSpec{
		Label:      defaultServiceLabel,
		Binary:     "/opt/ai receptionist/aireceptionist",
		WorkingDir: "/srv/aireceptionist",
		Config:     "/srv/aireceptionist/aireceptionist.yaml",
		ConfigDir:  "/srv/aireceptionist/configs/businesses",
		EnvFile:    "/srv/aireceptionist/.env",
		LogFile:    "/srv/aireceptionist/runtime/aireceptionist.log",
	}
}

func lines(v ...string) string { return strings.Join(v, string(rune(10))) + string(rune(10)) }

func parseTestPlist(t *testing.T, data []byte) map[string]any {
	t.Helper()
	type node struct {
		XMLName xml.Name
		Value   string `xml:",chardata"`
		Nodes   []node `xml:",any"`
	}
	var root node
	if err := xml.Unmarshal(data, &root); err != nil {
		t.Fatalf("invalid plist XML: %v", err)
	}
	if root.XMLName.Local != "plist" || len(root.Nodes) != 1 || root.Nodes[0].XMLName.Local != "dict" {
		t.Fatal("expected a plist containing a dict")
	}
	out := map[string]any{}
	items := root.Nodes[0].Nodes
	if len(items)%2 != 0 {
		t.Fatal("plist dict has odd number of elements")
	}
	for i := 0; i < len(items); i += 2 {
		v := items[i+1]
		switch v.XMLName.Local {
		case "array":
			var arr []string
			for _, x := range v.Nodes {
				arr = append(arr, x.Value)
			}
			out[items[i].Value] = arr
		case "true":
			out[items[i].Value] = true
		default:
			out[items[i].Value] = v.Value
		}
	}
	if exe, err := exec.LookPath("plutil"); err == nil {
		p := filepath.Join(t.TempDir(), "test.plist")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(exe, "-lint", p).CombinedOutput(); err != nil {
			t.Fatalf("plutil -lint: %v: %s", err, out)
		}
	}
	return out
}

func TestServicePlistGolden(t *testing.T) {
	s := goldenService()
	s.OS = "darwin"
	got, err := renderService(s)
	if err != nil {
		t.Fatal(err)
	}
	want := lines(
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">`,
		launchdMarkerLine,
		"<!-- Credentials are loaded by aireceptionist from .env in WorkingDirectory, or from the app config file. -->",
		`<plist version="1.0">`,
		"<dict>",
		"T<key>Label</key>",
		"T<string>com.apexnerdlabs.aireceptionist</string>",
		"T<key>ProgramArguments</key>",
		"T<array>",
		"TT<string>/opt/ai receptionist/aireceptionist</string>",
		"TT<string>serve</string>",
		"TT<string>--config</string>",
		"TT<string>/srv/aireceptionist/aireceptionist.yaml</string>",
		"TT<string>--config-dir</string>",
		"TT<string>/srv/aireceptionist/configs/businesses</string>",
		"T</array>",
		"T<key>WorkingDirectory</key>",
		"T<string>/srv/aireceptionist</string>",
		"T<key>RunAtLoad</key>",
		"T<true/>",
		"T<key>KeepAlive</key>",
		"T<true/>",
		"T<key>StandardOutPath</key>",
		"T<string>/srv/aireceptionist/runtime/aireceptionist.log</string>",
		"T<key>StandardErrorPath</key>",
		"T<string>/srv/aireceptionist/runtime/aireceptionist.log</string>",
		"T<key>ExitTimeOut</key>",
		"T<integer>40</integer>",
		"</dict>",
		"</plist>",
	)
	var converted []string
	for _, l := range strings.Split(want, string(rune(10))) {
		n := 0
		for n < len(l) && l[n] == 'T' {
			n++
		}
		converted = append(converted, strings.Repeat(string(rune(9)), n)+l[n:])
	}
	want = strings.Join(converted, string(rune(10)))
	if got != want {
		t.Fatalf("plist mismatch%sGOT:%s%sWANT:%s%s", NL, got, NL, want, NL)
	}
	p := parseTestPlist(t, []byte(got))
	if p["RunAtLoad"] != true || p["KeepAlive"] != true {
		t.Errorf("RunAtLoad/KeepAlive: %v", p)
	}

	s.Binary = `/tmp/a&b <c> "d"/aireceptionist`
	got, err = renderService(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "a&amp;b") {
		t.Errorf("XML not escaped: %s", got)
	}
	p = parseTestPlist(t, []byte(got))
	if args := p["ProgramArguments"].([]string); args[0] != s.Binary {
		t.Errorf("parsed binary %q, want %q", args[0], s.Binary)
	}
}

func TestServiceSystemdGolden(t *testing.T) {
	s := goldenService()
	s.OS = "linux"
	got, err := renderService(s)
	if err != nil {
		t.Fatal(err)
	}
	want := lines(
		systemdMarkerLine,
		"[Unit]",
		"Description=AI phone receptionist (aireceptionist)",
		"",
		"[Service]",
		"Type=simple",
		"WorkingDirectory=/srv/aireceptionist",
		`ExecStart="/opt/ai receptionist/aireceptionist" serve --config /srv/aireceptionist/aireceptionist.yaml --config-dir /srv/aireceptionist/configs/businesses`,
		"EnvironmentFile=-/srv/aireceptionist/.env",
		"StandardOutput=append:/srv/aireceptionist/runtime/aireceptionist.log",
		"StandardError=append:/srv/aireceptionist/runtime/aireceptionist.log",
		"Restart=on-failure",
		"RestartSec=5",
		"TimeoutStopSec=40",
		"",
		"[Install]",
		"WantedBy=default.target",
	)
	if got != want {
		t.Fatalf("user unit mismatch%sGOT:%s%sWANT:%s%s", NL, got, NL, want, NL)
	}
	s.System = true
	s.User = "receptionist"
	s.EnvFile = ""
	got, err = renderService(s)
	if err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(want, "Description=AI phone receptionist (aireceptionist)"+NL, "Description=AI phone receptionist (aireceptionist)"+NL+"Wants=network-online.target"+NL+"After=network-online.target"+NL, 1)
	want = strings.Replace(want, "Type=simple", "Type=simple"+NL+"User=receptionist", 1)
	want = strings.Replace(want, "EnvironmentFile=-/srv/aireceptionist/.env"+NL, "", 1)
	want = strings.Replace(want, "WantedBy=default.target", "WantedBy=multi-user.target", 1)
	if got != want {
		t.Fatalf("system unit mismatch%sGOT:%s%sWANT:%s%s", NL, got, NL, want, NL)
	}
}

var NL = string(rune(10))

func TestServiceSystemdQuoting(t *testing.T) {
	bs := string(rune(92))
	q := string(rune(34))
	cases := map[string]string{
		"/usr/bin/aireceptionist": "/usr/bin/aireceptionist",
		"/a b/c":                  q + "/a b/c" + q,
		"/a%b":                    q + "/a" + "%%" + "b" + q,
		"/a$b":                    q + "/a" + "$$" + "b" + q,
		"/a" + bs + "b":           q + "/a" + bs + bs + "b" + q,
		"/a" + q + "b":            q + "/a" + bs + q + "b" + q,
		";":                       q + ";" + q,
	}
	for in, want := range cases {
		if got := systemdArg(in); got != want {
			t.Errorf("systemdArg(%q) = %q, want %q", in, got, want)
		}
	}
	s := goldenService()
	s.OS = "linux"
	s.WorkingDir = "/srv/x" + NL + "ExecStartPre=/bin/bad"
	if _, err := renderService(s); err == nil {
		t.Error("newline in path should be rejected")
	}
}

func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			out = append(out, rel+"/")
		} else {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out = append(out, rel+"="+string(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestServiceDryRunAndSecrets(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newServiceFixture(t, goos)
			mustWrite(t, filepath.Join(f.dir, ".env"), "LIVEKIT_API_SECRET=dotenv-secret-value"+NL)
			mustWrite(t, filepath.Join(f.dir, "my app.yaml"), "livekit_api_key: file-secret-value"+NL)
			t.Setenv("LIVEKIT_URL", "env-secret-value")
			t.Setenv("OPENAI_API_KEY", "openai-secret-value")
			loadDotenv(".env")
			t.Cleanup(func() { os.Unsetenv("LIVEKIT_API_SECRET") })
			wd := filepath.Join(f.dir, "work dir")
			mustWrite(t, filepath.Join(wd, "keep"), "x")

			before := tree(t, f.dir)
			code, out := f.cli(t, "--config", "my app.yaml", "service", "install", "--dry-run", "--now", "--config-dir", "configs", "--working-dir", wd)
			if code != 0 {
				t.Fatalf("dry run exit %d: %s", code, out)
			}
			for _, secret := range []string{"dotenv-secret-value", "file-secret-value", "env-secret-value", "openai-secret-value"} {
				if strings.Contains(out, secret) {
					t.Errorf("output contains secret %s", secret)
				}
			}
			for _, want := range []string{"Target: " + f.home, filepath.Join(f.dir, "my app.yaml"), filepath.Join(f.dir, "configs"), wd, filepath.Join(f.dir, "bin", "aireceptionist")} {
				if !strings.Contains(out, want) {
					t.Errorf("dry run missing %q:%s%s", want, NL, out)
				}
			}
			if strings.Contains(out, "--detach") {
				t.Error("service must run serve in the foreground")
			}
			if after := tree(t, f.dir); !reflect.DeepEqual(before, after) {
				t.Errorf("dry run changed files")
			}
			if len(f.calls) != 0 {
				t.Errorf("dry run executed commands: %v", f.calls)
			}
			code, out = f.cli(t, "--config", "my app.yaml", "service", "install")
			if code != 0 {
				t.Fatalf("install exit %d: %s", code, out)
			}
			target, _ := serviceTarget(currentServiceHost, goos, defaultServiceLabel, false)
			b, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "secret-value") {
				t.Errorf("installed file contains a secret")
			}
			if len(f.calls) != 0 {
				t.Errorf("install without --now executed commands: %v", f.calls)
			}
			if !strings.Contains(out, "To load or enable:") {
				t.Errorf("missing load command: %s", out)
			}
		})
	}
}

func TestServiceLifecycle(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newServiceFixture(t, goos)
			label := "com.example.receptionist"
			target, err := serviceTarget(currentServiceHost, goos, label, false)
			if err != nil {
				t.Fatal(err)
			}
			if code, out := f.cli(t, "service", "status", "--label", label); code != 1 || !strings.Contains(out, "Not installed: "+target) {
				t.Fatalf("status before install: %d %s", code, out)
			}
			if code, out := f.cli(t, "service", "install", "--label", label, "--now"); code != 0 {
				t.Fatalf("install: %d %s", code, out)
			}
			calls := strings.Join(f.calls, NL)
			want := shellJoin("launchctl", "bootstrap", "gui/501", target)
			state := "State: loaded"
			if goos == "linux" {
				want = "systemctl --user enable --now " + label + ".service"
				state = "State: active"
				if !strings.Contains(calls, "systemctl --user daemon-reload") {
					t.Errorf("missing daemon-reload: %s", calls)
				}
			}
			if !strings.Contains(calls, want) {
				t.Errorf("calls %s missing %s", calls, want)
			}
			f.loaded = true
			if code, out := f.cli(t, "service", "status", "--label", label); code != 0 || !strings.Contains(out, "Installed: "+target) || !strings.Contains(out, state) {
				t.Errorf("status: %d %s", code, out)
			}
			f.calls = nil
			if code, out := f.cli(t, "service", "uninstall", "--label", label, "--dry-run"); code != 0 || !strings.Contains(out, target) {
				t.Errorf("uninstall dry run: %d %s", code, out)
			}
			if _, err := os.Stat(target); err != nil || len(f.calls) != 0 {
				t.Errorf("uninstall dry run changed state: %v %v", err, f.calls)
			}
			if code, out := f.cli(t, "service", "uninstall", "--label", label); code != 0 {
				t.Fatalf("uninstall: %d %s", code, out)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Errorf("service file still exists: %v", err)
			}
			if len(f.calls) == 0 {
				t.Error("uninstall did not contact the service manager")
			}
		})
	}
}

func TestServiceRefusesUnmarkedFiles(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newServiceFixture(t, goos)
			target, _ := serviceTarget(currentServiceHost, goos, defaultServiceLabel, false)
			foreign := "foreign service" + NL + serviceMarker + NL
			mustWrite(t, target, foreign)
			for _, args := range [][]string{
				{"service", "install"},
				{"service", "install", "--now"},
				{"service", "uninstall"},
				{"service", "uninstall", "--dry-run"},
			} {
				if code, out := f.cli(t, args...); code == 0 {
					t.Errorf("%v succeeded: %s", args, out)
				}
			}
			if b, _ := os.ReadFile(target); string(b) != foreign {
				t.Errorf("foreign file changed: %q", b)
			}
			if len(f.calls) != 0 {
				t.Errorf("foreign file triggered commands: %v", f.calls)
			}
			if code, out := f.cli(t, "service", "install", "--force"); code != 0 {
				t.Errorf("force install: %d %s", code, out)
			}
			if code, out := f.cli(t, "service", "install"); code != 0 {
				t.Errorf("update own file: %d %s", code, out)
			}
		})
	}
}

func TestServiceSystemAndUnsupported(t *testing.T) {
	f := newServiceFixture(t, "linux")
	if code, out := f.cli(t, "service", "install", "--system"); code == 0 || !strings.Contains(out, "requires root") {
		t.Errorf("system install as non-root: %d %s", code, out)
	}
	if _, err := os.Stat(currentServiceHost.sysDir); !os.IsNotExist(err) {
		t.Error("non-root system install wrote files")
	}
	code, out := f.cli(t, "service", "install", "--system", "--dry-run")
	if code != 0 || !strings.Contains(out, "WantedBy=multi-user.target") {
		t.Errorf("system dry run: %d %s", code, out)
	}
	f.euid = 0
	if code, out := f.cli(t, "service", "install", "--system", "--now"); code != 0 {
		t.Fatalf("system install as root: %d %s", code, out)
	}
	if !strings.Contains(strings.Join(f.calls, NL), "systemctl enable --now aireceptionist.service") {
		t.Errorf("system calls: %v", f.calls)
	}
	if code, out := f.cli(t, "service", "install", "--label", "../escape"); code == 0 {
		t.Errorf("bad label accepted: %s", out)
	}

	f2 := newServiceFixture(t, "windows")
	for _, a := range []string{"install", "uninstall", "status"} {
		if code, out := f2.cli(t, "service", a); code != 2 || !strings.Contains(out, "not supported") {
			t.Errorf("windows %s: %d %s", a, code, out)
		}
	}
}
