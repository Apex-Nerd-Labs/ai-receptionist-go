package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestResolveLLMConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	appCfg := filepath.Join(dir, "aireceptionist.yaml")
	if err := os.WriteFile(appCfg, []byte(`llm:
  provider: openai
  base_url: https://app.example/v1
  model: app-model
  max_tokens: 200
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAppConfig(appCfg); err != nil {
		t.Fatalf("loadAppConfig: %v", err)
	}
	defer func() { _ = loadAppConfig("") }()

	bcfg := &config.BusinessConfig{
		LLM: &config.LLMConfig{
			Provider: "anthropic",
			Model:    "biz-model",
		},
	}

	// Business YAML overrides app config; app config fills unset fields.
	got, err := resolveLLMConfig(nil, bcfg)
	if err != nil {
		t.Fatalf("resolveLLMConfig: %v", err)
	}
	if got.Provider != "anthropic" || got.Model != "biz-model" || got.BaseURL != "https://app.example/v1" || got.MaxTokens != 200 {
		t.Errorf("got = %+v", got)
	}

	// Env var overrides business YAML.
	t.Setenv("AIRECEPTIONIST_LLM_MODEL", "env-model")
	got, err = resolveLLMConfig(nil, bcfg)
	if err != nil {
		t.Fatalf("resolveLLMConfig env: %v", err)
	}
	if got.Model != "env-model" {
		t.Errorf("expected env-model, got %q", got.Model)
	}

	// CLI flag overrides env var.
	cmd := newLLMCmd()
	testCmd, _, _ := cmd.Find([]string{"test"})
	_ = testCmd.Flags().Set("model", "flag-model")
	got, err = resolveLLMConfig(testCmd.Flags(), bcfg)
	if err != nil {
		t.Fatalf("resolveLLMConfig flag: %v", err)
	}
	if got.Model != "flag-model" {
		t.Errorf("expected flag-model, got %q", got.Model)
	}
}

func TestLLMTestCommandOpenAIStreamingAndTools(t *testing.T) {
	secret := "sk-cli-secret-do-not-print-999"
	t.Setenv("TEST_LLM_KEY", secret)

	var turn atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := turn.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			fmt.Fprint(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"get_business_hours\",\"arguments\":\"{\\\"day\\\":\\\"monday\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"id\":\"2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Monday hours are 9 AM to 5 PM.\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":9,\"total_tokens\":29}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"llm", "test",
		"--provider", "openai",
		"--base-url", srv.URL + "/v1",
		"--model", "test-model",
		"--api-key-env", "TEST_LLM_KEY",
		"--tools",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute failed: %v (stderr=%s)", err, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Tool calls received (1)") || !strings.Contains(out, "Monday hours are 9 AM to 5 PM.") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if !strings.Contains(out, "TTFT:") || !strings.Contains(out, "Usage: input=30 output=14 total=44") {
		t.Errorf("missing metrics in output:\n%s", out)
	}
	if strings.Contains(out, secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("API key leaked in CLI output")
	}
}

func TestLLMTestCommandAnthropicStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude\",\"content\":[],\"usage\":{\"input_tokens\":11,\"output_tokens\":1}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello! How may I help?\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":7}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()

	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"llm", "test",
		"--provider", "anthropic",
		"--base-url", srv.URL,
		"--model", "claude-sonnet-4-5",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute failed: %v (stderr=%s)", err, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Hello! How may I help?") || !strings.Contains(out, "TTFT:") || !strings.Contains(out, "Usage: input=11 output=7 total=18") {
		t.Errorf("unexpected output:\n%s", out)
	}
}
