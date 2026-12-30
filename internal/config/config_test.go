package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExampleConfigsLoad(t *testing.T) {
	for _, name := range []string{"example-dental.yaml", "example-workers-comp.yaml"} {
		t.Setenv("EXAMPLE_RESEND_API_KEY", "test-placeholder")
		cfg, err := Load(filepath.Join("..", "..", "configs", "businesses", name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cfg.Business.Name == "" || cfg.Voice.Model == "" {
			t.Fatalf("%s: missing fields", name)
		}
		if cfg.Retention.RecordingsDays != 90 {
			t.Errorf("%s: retention default", name)
		}
	}
	cfg, _ := Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if cfg.Hours.Saturday != nil || cfg.Hours.Sunday != nil {
		t.Errorf("closed days should be nil")
	}
	if cfg.Hours.Wednesday == nil || cfg.Hours.Wednesday.Close != "12:00" {
		t.Errorf("wednesday hours wrong")
	}
	if cfg.Hours.For(time.Monday) == nil {
		t.Errorf("monday should be open")
	}
}

const fileCh = "- type: file\n      file_path: ./messages/"

func TestEnvInterpolation(t *testing.T) {
	t.Setenv("TEST_HOOK", "https://example.com/hook")
	y := strings.Replace(baseYAML, fileCh, "- type: webhook\n      url: @@TEST_HOOK@@", 1)
	y = strings.ReplaceAll(y, "@@", "$")
	y = strings.ReplaceAll(y, "$TEST_HOOK$", "${TEST_HOOK}")
	cfg, err := Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Messages.Channels[0].URL != "https://example.com/hook" {
		t.Fatalf("interpolation failed: %q", cfg.Messages.Channels[0].URL)
	}
	os.Unsetenv("TEST_MISSING_VAR")
	if _, err := Parse([]byte(strings.Replace(y, "TEST_HOOK", "TEST_MISSING_VAR", 1))); err == nil {
		t.Fatal("expected error for missing env var")
	}
}

const baseYAML = `
business: { name: "T", type: "office", timezone: "America/Denver" }
greeting: "Hi"
personality: "Nice"
hours:
  monday: { open: "08:00", close: "17:00" }
  saturday: closed
after_hours_message: "Closed"
messages:
  channels:
    - type: file
      file_path: ./messages/
`

func TestValidationErrors(t *testing.T) {
	cases := map[string]string{
		"bad tz":                              strings.Replace(baseYAML, "America/Denver", "Mars/Base", 1),
		"bad time":                            strings.Replace(baseYAML, "08:00", "8am", 1),
		"no channels":                         strings.Replace(baseYAML, "channels:\n    "+fileCh, "channels: []", 1),
		"bad webhook":                         strings.Replace(baseYAML, fileCh, "- type: webhook\n      url: file:///etc/passwd", 1),
		"bad mode":                            baseYAML + "agent: { mode: wizard }\n",
		"email channel without email section": strings.Replace(baseYAML, fileCh, "- type: email\n      to: [a@b.c]", 1),
	}
	for name, y := range cases {
		if _, err := Parse([]byte(y)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := Parse([]byte(baseYAML)); err != nil {
		t.Fatalf("base should load: %v", err)
	}
}
