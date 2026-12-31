package tools

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/prompt"
)

func dental(t *testing.T) *config.BusinessConfig {
	c, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLookupFAQ(t *testing.T) {
	c := dental(t)
	if a, m := LookupFAQ(c, "insurance"); m == "" || !strings.Contains(a, "Delta Dental") {
		t.Errorf("insurance should match, got %q", a)
	}
	if _, m := LookupFAQ(c, "Do you accept my insurance? I have Aetna"); m == "" {
		t.Errorf("reverse substring should match")
	}
	if a, m := LookupFAQ(c, "quantum physics"); m != "" || a != NoFAQMatch {
		t.Errorf("expected no match")
	}
}

func TestBusinessHours(t *testing.T) {
	c := dental(t)
	ny, _ := time.LoadLocation("America/New_York")
	// Monday 2026-12-28 10:00 New York -> open
	if !IsOpen(c, time.Date(2026, 12, 28, 10, 0, 0, 0, ny)) {
		t.Error("monday 10 should be open")
	}
	if IsOpen(c, time.Date(2026, 12, 28, 18, 0, 0, 0, ny)) {
		t.Error("monday 18 should be closed")
	}
	if IsOpen(c, time.Date(2026, 12, 26, 10, 0, 0, 0, ny)) {
		t.Error("saturday should be closed")
	}
	h := GetBusinessHours(c, time.Date(2026, 12, 26, 10, 0, 0, 0, ny))
	if h.Open || !strings.Contains(h.Text, "currently closed") || !strings.Contains(h.Text, "Our office is currently closed") {
		t.Errorf("unexpected text: %s", h.Text)
	}
}

func TestPrompt(t *testing.T) {
	c := dental(t)
	p := prompt.BuildSystemPrompt(c)
	for _, want := range []string{"You are the receptionist for Acme Dental", "Front Desk", "FREQUENTLY ASKED QUESTIONS", "English", "Spanish", "Saturday: Closed"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	c.Agent.Mode = "intake_only"
	p = prompt.BuildSystemPrompt(c)
	if strings.Contains(p, "DEPARTMENTS YOU CAN TRANSFER TO") || !strings.Contains(p, "automated intake system") {
		t.Error("intake_only prompt wrong")
	}
}
