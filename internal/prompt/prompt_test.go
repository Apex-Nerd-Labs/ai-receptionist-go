package prompt

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestBuildSystemPrompt(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	p := BuildSystemPrompt(cfg)
	for _, want := range []string{"Acme Dental", "Delta Dental", "Billing"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	if LanguageName("es") == "" || LanguageName("es") == "es" {
		t.Errorf("language name es = %q", LanguageName("es"))
	}
}
