package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExampleLLMConfigsLoad(t *testing.T) {
	for _, name := range []string{
		"example-llm-openrouter.yaml",
		"example-llm-ollama.yaml",
		"example-llm-anthropic.yaml",
		"example-llm-deepgram-elevenlabs.yaml",
		"example-llm-deepgram-cartesia.yaml",
	} {
		cfg, err := Load(filepath.Join("..", "..", "configs", "businesses", name))
		if err != nil {
			t.Fatalf("%s failed to load: %v", name, err)
		}
		if cfg.LLM == nil {
			t.Fatalf("%s: expected llm section", name)
		}
		if cfg.LLM.Model == "" {
			t.Errorf("%s: expected llm.model", name)
		}
	}
}

func TestLLMConfigValidation(t *testing.T) {
	baseYAML := func(llmSection string) []byte {
		return []byte(`business:
  name: "Test"
  type: "office"
  timezone: "America/Denver"
voice:
  voice_id: "alloy"
  model: "gpt-realtime"
` + llmSection + `
languages:
  primary: "en"
  allowed: ["en"]
greeting: "Hello"
personality: "Helpful"
hours:
  monday: { open: "09:00", close: "17:00" }
  tuesday: closed
  wednesday: closed
  thursday: closed
  friday: closed
  saturday: closed
  sunday: closed
after_hours_message: "Closed"
routing:
  - name: "Desk"
    number: "+15550101001"
    description: "Desk"
messages:
  channels:
    - type: "file"
      file_path: "runtime/messages"
sip:
  transfer_uri_template: "tel:{number}"
`)
	}

	cases := []struct {
		name    string
		section string
		wantErr string
	}{
		{
			name:    "bad provider",
			section: "llm:\n  provider: bogus\n",
			wantErr: "llm.provider must be realtime, openai, or anthropic",
		},
		{
			name:    "openai missing model",
			section: "llm:\n  provider: openai\n",
			wantErr: "llm.model is required",
		},
		{
			name:    "anthropic bad base url",
			section: "llm:\n  provider: anthropic\n  model: claude-sonnet-4-5\n  base_url: ftp://bad\n",
			wantErr: "llm.base_url must be a valid http:// or https:// URL",
		},
		{
			name:    "anthropic temperature out of range",
			section: "llm:\n  provider: anthropic\n  model: claude-sonnet-4-5\n  temperature: 1.5\n",
			wantErr: "llm.temperature must be between 0 and 1",
		},
		{
			name:    "bad stt url",
			section: "llm:\n  provider: openai\n  model: llama3.2\n  stt:\n    base_url: not-a-url\n",
			wantErr: "llm.stt.base_url must be a valid http(s):// or ws(s):// URL",
		},
		{
			name:    "valid local ollama without api key",
			section: "llm:\n  provider: openai\n  base_url: http://localhost:11434/v1\n  model: llama3.2\n",
			wantErr: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(baseYAML(tc.section))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestSpeechProviderValidation(t *testing.T) {
	mk := func(speech string) []byte {
		return []byte(`business:
  name: "Test"
  type: "office"
  timezone: "America/Denver"
voice:
  voice_id: "alloy"
  model: "gpt-realtime"
llm:
  provider: anthropic
  model: claude-sonnet-4-5
` + speech + `
languages:
  primary: "en"
  allowed: ["en"]
greeting: "Hello"
personality: "Helpful"
hours:
  monday: { open: "09:00", close: "17:00" }
  tuesday: closed
  wednesday: closed
  thursday: closed
  friday: closed
  saturday: closed
  sunday: closed
after_hours_message: "Closed"
routing:
  - name: "Desk"
    number: "+15550101001"
    description: "Desk"
messages:
  channels:
    - type: "file"
      file_path: "runtime/messages"
sip:
  transfer_uri_template: "tel:{number}"
`)
	}

	if _, err := Parse(mk("  stt:\n    provider: bogus\n")); err == nil || !strings.Contains(err.Error(), "llm.stt.provider must be openai or deepgram") {
		t.Fatalf("expected bad stt provider error, got %v", err)
	}
	if _, err := Parse(mk("  tts:\n    provider: bogus\n")); err == nil || !strings.Contains(err.Error(), "llm.tts.provider must be openai, elevenlabs, or cartesia") {
		t.Fatalf("expected bad tts provider error, got %v", err)
	}
	if _, err := Parse(mk("  stt:\n    provider: deepgram\n    base_url: wss://api.deepgram.com\n    endpointing_ms: -1\n")); err == nil || !strings.Contains(err.Error(), "llm.stt.endpointing_ms") {
		t.Fatalf("expected negative endpointing_ms error, got %v", err)
	}
	cfg, err := Parse(mk("  stt:\n    provider: deepgram\n    base_url: wss://api.deepgram.com\n  tts:\n    provider: elevenlabs\n    base_url: wss://api.elevenlabs.io\n"))
	if err != nil {
		t.Fatalf("expected valid deepgram+elevenlabs config, got %v", err)
	}
	var sawVoiceWarn bool
	for _, w := range cfg.Warnings {
		if strings.Contains(w, "llm.tts.voice") {
			sawVoiceWarn = true
		}
	}
	if !sawVoiceWarn {
		t.Errorf("expected warning for missing elevenlabs voice_id, warnings=%v", cfg.Warnings)
	}
}
