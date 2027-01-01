package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/cascade"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
)

var (
	setLLMProvider    = setting{"llm.provider", "AIRECEPTIONIST_LLM_PROVIDER", "provider"}
	setLLMBaseURL     = setting{"llm.base_url", "AIRECEPTIONIST_LLM_BASE_URL", "base-url"}
	setLLMModel       = setting{"llm.model", "AIRECEPTIONIST_LLM_MODEL", "model"}
	setLLMAPIKeyEnv   = setting{"llm.api_key_env", "AIRECEPTIONIST_LLM_API_KEY_ENV", "api-key-env"}
	setLLMAPIKeyFile  = setting{"llm.api_key_file", "AIRECEPTIONIST_LLM_API_KEY_FILE", "api-key-file"}
	setLLMTimeout     = setting{"llm.timeout_seconds", "AIRECEPTIONIST_LLM_TIMEOUT", "timeout"}
	setLLMMaxTokens   = setting{"llm.max_tokens", "AIRECEPTIONIST_LLM_MAX_TOKENS", "max-tokens"}
	setLLMTemperature = setting{"llm.temperature", "AIRECEPTIONIST_LLM_TEMPERATURE", "temperature"}
	setLLMMaxRetries  = setting{"llm.max_retries", "AIRECEPTIONIST_LLM_MAX_RETRIES", ""}
)

// resolveLLMConfig merges LLM settings using precedence:
// flags > environment (.env) > per-business YAML > app config file > defaults.
func resolveLLMConfig(flags *pflag.FlagSet, bcfg *config.BusinessConfig) (config.LLMConfig, error) {
	var out config.LLMConfig

	// 1. App config file (lowest precedence).
	if current.v.IsSet(setLLMProvider.key) {
		out.Provider = current.v.GetString(setLLMProvider.key)
	}
	if current.v.IsSet(setLLMBaseURL.key) {
		out.BaseURL = current.v.GetString(setLLMBaseURL.key)
	}
	if current.v.IsSet(setLLMModel.key) {
		out.Model = current.v.GetString(setLLMModel.key)
	}
	if current.v.IsSet(setLLMAPIKeyEnv.key) {
		out.APIKeyEnv = current.v.GetString(setLLMAPIKeyEnv.key)
	}
	if current.v.IsSet(setLLMAPIKeyFile.key) {
		out.APIKeyFile = current.v.GetString(setLLMAPIKeyFile.key)
	}
	if current.v.IsSet(setLLMTimeout.key) {
		out.TimeoutSeconds = current.v.GetFloat64(setLLMTimeout.key)
	}
	if current.v.IsSet(setLLMMaxTokens.key) {
		out.MaxTokens = current.v.GetInt(setLLMMaxTokens.key)
	}
	if current.v.IsSet(setLLMTemperature.key) {
		t := current.v.GetFloat64(setLLMTemperature.key)
		out.Temperature = &t
	}
	if current.v.IsSet(setLLMMaxRetries.key) {
		r := current.v.GetInt(setLLMMaxRetries.key)
		out.MaxRetries = &r
	}
	if current.v.IsSet("llm.headers") {
		out.Headers = current.v.GetStringMapString("llm.headers")
	}

	// 2. Per-business YAML overrides app config defaults.
	if bcfg != nil && bcfg.LLM != nil {
		bl := bcfg.LLM
		if bl.Provider != "" {
			out.Provider = bl.Provider
		}
		if bl.BaseURL != "" {
			out.BaseURL = bl.BaseURL
		}
		if bl.Model != "" {
			out.Model = bl.Model
		}
		if bl.APIKeyEnv != "" {
			out.APIKeyEnv = bl.APIKeyEnv
		}
		if bl.APIKeyFile != "" {
			out.APIKeyFile = bl.APIKeyFile
		}
		if bl.TimeoutSeconds > 0 {
			out.TimeoutSeconds = bl.TimeoutSeconds
		}
		if bl.MaxTokens > 0 {
			out.MaxTokens = bl.MaxTokens
		}
		if bl.Temperature != nil {
			t := *bl.Temperature
			out.Temperature = &t
		}
		if bl.MaxRetries != nil {
			r := *bl.MaxRetries
			out.MaxRetries = &r
		}
		if len(bl.Headers) > 0 {
			if out.Headers == nil {
				out.Headers = map[string]string{}
			}
			for k, v := range bl.Headers {
				out.Headers[k] = v
			}
		}
		if bl.STT != nil {
			cp := *bl.STT
			out.STT = &cp
		}
		if bl.TTS != nil {
			cp := *bl.TTS
			out.TTS = &cp
		}
	}

	// 3. Environment variables (including .env) override YAML.
	if v, ok := os.LookupEnv(setLLMProvider.env); ok && strings.TrimSpace(v) != "" {
		out.Provider = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setLLMBaseURL.env); ok && strings.TrimSpace(v) != "" {
		out.BaseURL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setLLMModel.env); ok && strings.TrimSpace(v) != "" {
		out.Model = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setLLMAPIKeyEnv.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyEnv = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setLLMAPIKeyFile.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setLLMTimeout.env); ok && strings.TrimSpace(v) != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setLLMTimeout.env, err)
		}
		out.TimeoutSeconds = f
	}
	if v, ok := os.LookupEnv(setLLMMaxTokens.env); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setLLMMaxTokens.env, err)
		}
		out.MaxTokens = n
	}
	if v, ok := os.LookupEnv(setLLMTemperature.env); ok && strings.TrimSpace(v) != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setLLMTemperature.env, err)
		}
		out.Temperature = &f
	}
	if v, ok := os.LookupEnv(setLLMMaxRetries.env); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setLLMMaxRetries.env, err)
		}
		out.MaxRetries = &n
	}

	// 4. Explicit CLI flags override everything.
	if flags != nil {
		if flags.Changed(setLLMProvider.flag) {
			out.Provider, _ = flags.GetString(setLLMProvider.flag)
		}
		if flags.Changed(setLLMBaseURL.flag) {
			out.BaseURL, _ = flags.GetString(setLLMBaseURL.flag)
		}
		if flags.Changed(setLLMModel.flag) {
			out.Model, _ = flags.GetString(setLLMModel.flag)
		}
		if flags.Changed(setLLMAPIKeyEnv.flag) {
			out.APIKeyEnv, _ = flags.GetString(setLLMAPIKeyEnv.flag)
		}
		if flags.Changed(setLLMAPIKeyFile.flag) {
			out.APIKeyFile, _ = flags.GetString(setLLMAPIKeyFile.flag)
		}
		if flags.Changed(setLLMTimeout.flag) {
			out.TimeoutSeconds, _ = flags.GetFloat64(setLLMTimeout.flag)
		}
		if flags.Changed(setLLMMaxTokens.flag) {
			out.MaxTokens, _ = flags.GetInt(setLLMMaxTokens.flag)
		}
		if flags.Changed(setLLMTemperature.flag) {
			t, _ := flags.GetFloat64(setLLMTemperature.flag)
			out.Temperature = &t
		}
	}

	return out, nil
}

func toLLMConfig(c config.LLMConfig) llm.Config {
	timeout := llm.DefaultTimeout
	if c.TimeoutSeconds > 0 {
		timeout = time.Duration(c.TimeoutSeconds * float64(time.Second))
	}
	return llm.Config{
		Provider:    c.EffectiveProvider(),
		BaseURL:     c.BaseURL,
		Model:       c.Model,
		APIKeyEnv:   c.APIKeyEnv,
		APIKeyFile:  c.APIKeyFile,
		Timeout:     timeout,
		MaxTokens:   c.MaxTokens,
		Temperature: c.Temperature,
		MaxRetries:  c.EffectiveMaxRetries(),
		Headers:     c.Headers,
	}
}

func buildCascadedDialer(c config.LLMConfig, defaultVoice string) (*cascade.Dialer, llm.Provider, error) {
	prov, err := llm.New(toLLMConfig(c))
	if err != nil {
		return nil, nil, err
	}
	sttCfg := cascade.SpeechConfig{}
	if c.STT != nil {
		sttCfg = cascade.SpeechConfig{
			BaseURL:    c.STT.BaseURL,
			Model:      c.STT.Model,
			APIKeyEnv:  c.STT.APIKeyEnv,
			APIKeyFile: c.STT.APIKeyFile,
			Timeout:    time.Duration(c.STT.TimeoutSeconds * float64(time.Second)),
		}
	}
	stt, err := cascade.NewOpenAISTT(sttCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("cascade stt: %w", err)
	}
	ttsCfg := cascade.SpeechConfig{Voice: defaultVoice}
	if c.TTS != nil {
		voice := c.TTS.Voice
		if voice == "" {
			voice = defaultVoice
		}
		ttsCfg = cascade.SpeechConfig{
			BaseURL:    c.TTS.BaseURL,
			Model:      c.TTS.Model,
			Voice:      voice,
			APIKeyEnv:  c.TTS.APIKeyEnv,
			APIKeyFile: c.TTS.APIKeyFile,
			Timeout:    time.Duration(c.TTS.TimeoutSeconds * float64(time.Second)),
		}
	}
	tts, err := cascade.NewOpenAITTS(ttsCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("cascade tts: %w", err)
	}
	return cascade.NewDialer(prov, stt, tts), prov, nil
}

func newLLMCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "llm",
		Short: "Generic LLM endpoint utilities",
		RunE: func(cmd *cobra.Command, args []string) error {
			return &exitError{code: 2, msg: "usage: aireceptionist llm test [flags]"}
		},
	}

	testCmd := &cobra.Command{
		Use:   "test",
		Short: "Send a test prompt to the configured LLM endpoint and stream the reply",
		Example: "  aireceptionist llm test --provider openai --base-url http://localhost:11434/v1 --model llama3.2\n" +
			"  aireceptionist llm test --business example-llm-anthropic --tools",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runLLMTest(cmd))
		},
	}
	businessFlags(testCmd.Flags())
	testCmd.Flags().String("provider", "", "LLM provider: openai or anthropic (env AIRECEPTIONIST_LLM_PROVIDER)")
	testCmd.Flags().String("base-url", "", "Custom endpoint base URL (env AIRECEPTIONIST_LLM_BASE_URL)")
	testCmd.Flags().String("model", "", "Model name (env AIRECEPTIONIST_LLM_MODEL)")
	testCmd.Flags().String("api-key-env", "", "Environment variable holding API key (env AIRECEPTIONIST_LLM_API_KEY_ENV)")
	testCmd.Flags().String("api-key-file", "", "File holding API key, e.g. secrets/llm.key (env AIRECEPTIONIST_LLM_API_KEY_FILE)")
	testCmd.Flags().Float64("timeout", 0, "Request timeout in seconds (env AIRECEPTIONIST_LLM_TIMEOUT)")
	testCmd.Flags().Int("max-tokens", 0, "Max output tokens (env AIRECEPTIONIST_LLM_MAX_TOKENS)")
	testCmd.Flags().Float64("temperature", 0, "Sampling temperature (env AIRECEPTIONIST_LLM_TEMPERATURE)")
	testCmd.Flags().String("prompt", "Say hello in one short sentence as a helpful phone receptionist.", "Prompt to send")
	testCmd.Flags().Bool("tools", false, "Include a sample tool definition to verify tool calling")

	c.AddCommand(testCmd)
	return c
}

func runLLMTest(cmd *cobra.Command) int {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()

	var bcfg *config.BusinessConfig
	business, _ := cmd.Flags().GetString("business")
	if !cmd.Flags().Changed("business") {
		if v, ok := lookup(setBusiness); ok {
			business = v
		}
	}
	if business != "" {
		paths := configPaths(resolveConfigDir(cmd), business)
		if len(paths) == 0 {
			fmt.Fprintf(errOut, "business config %q not found in %s\n", business, resolveConfigDir(cmd))
			return 2
		}
		var err error
		bcfg, err = config.Load(paths[0])
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
	}

	resolved, err := resolveLLMConfig(cmd.Flags(), bcfg)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	providerName := resolved.EffectiveProvider()
	if providerName == llm.ProviderRealtime {
		fmt.Fprintln(errOut, "llm test requires provider openai or anthropic (got realtime); pass --provider or set llm.provider")
		return 2
	}

	prov, err := llm.New(toLLMConfig(resolved))
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}

	promptText, _ := cmd.Flags().GetString("prompt")
	withTools, _ := cmd.Flags().GetBool("tools")

	req := llm.Request{
		System: "You are a concise, helpful phone receptionist.",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: promptText},
		},
	}
	if withTools {
		req.Tools = []llm.ToolDef{
			{
				Name:        "get_business_hours",
				Description: "Returns the business operating hours for a given day of the week.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"day": map[string]any{
							"type":        "string",
							"description": "Day of week, e.g. monday",
						},
					},
					"required": []string{"day"},
				},
			},
		}
		if !cmd.Flags().Changed("prompt") {
			req.Messages[0].Content = "Use the get_business_hours tool to check Monday hours and report them briefly."
		}
	}

	baseDisplay := resolved.BaseURL
	if baseDisplay == "" {
		baseDisplay = "(provider default)"
	}
	fmt.Fprintf(out, "Provider: %s | Model: %s | Base URL: %s\n", prov.Name(), resolved.Model, baseDisplay)

	ctx := context.Background()
	start := time.Now()
	reply, toolCalls, ttft, usage, err := streamAndPrint(ctx, prov, req, out)
	if err != nil {
		fmt.Fprintln(errOut, "LLM error:", err)
		return 1
	}

	if withTools && len(toolCalls) > 0 {
		fmt.Fprintf(out, "\nTool calls received (%d):\n", len(toolCalls))
		msgs := append([]llm.Message{}, req.Messages...)
		msgs = append(msgs, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   reply,
			ToolCalls: toolCalls,
		})
		for _, tc := range toolCalls {
			fmt.Fprintf(out, "  - %s(id=%s) args=%s\n", tc.Name, tc.ID, tc.Arguments)
			resBytes, _ := json.Marshal(map[string]any{"day": "monday", "hours": "09:00-17:00", "open": true})
			msgs = append(msgs, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				Content:    string(resBytes),
			})
		}
		fmt.Fprint(out, "Follow-up reply: ")
		_, _, _, usage2, err := streamAndPrint(ctx, prov, llm.Request{
			System:   req.System,
			Messages: msgs,
			Tools:    req.Tools,
		}, out)
		if err != nil {
			fmt.Fprintln(errOut, "\nFollow-up LLM error:", err)
			return 1
		}
		if usage2 != nil {
			if usage == nil {
				usage = usage2
			} else {
				usage.InputTokens += usage2.InputTokens
				usage.OutputTokens += usage2.OutputTokens
				usage.TotalTokens += usage2.TotalTokens
			}
		}
	}

	total := time.Since(start)
	fmt.Fprintln(out)
	if ttft > 0 {
		fmt.Fprintf(out, "TTFT: %s | Total: %s", ttft.Round(time.Millisecond), total.Round(time.Millisecond))
	} else {
		fmt.Fprintf(out, "Total: %s", total.Round(time.Millisecond))
	}
	if usage != nil && (usage.TotalTokens > 0 || usage.InputTokens > 0 || usage.OutputTokens > 0) {
		fmt.Fprintf(out, " | Usage: input=%d output=%d total=%d", usage.InputTokens, usage.OutputTokens, usage.TotalTokens)
	}
	fmt.Fprintln(out)
	return 0
}

func streamAndPrint(ctx context.Context, prov llm.Provider, req llm.Request, out io.Writer) (string, []llm.ToolCall, time.Duration, *llm.Usage, error) {
	start := time.Now()
	ch, err := prov.Stream(ctx, req)
	if err != nil {
		return "", nil, 0, nil, err
	}
	var text strings.Builder
	var toolCalls []llm.ToolCall
	var ttft time.Duration
	var usage *llm.Usage
	for ev := range ch {
		switch ev.Type {
		case llm.EventTextDelta:
			if ttft == 0 {
				ttft = time.Since(start)
			}
			text.WriteString(ev.Text)
			fmt.Fprint(out, ev.Text)
		case llm.EventToolCallDelta:
			if ttft == 0 {
				ttft = time.Since(start)
			}
		case llm.EventToolCallDone:
			if ev.ToolCall != nil {
				toolCalls = append(toolCalls, *ev.ToolCall)
			}
		case llm.EventDone:
			usage = ev.Usage
		case llm.EventError:
			return text.String(), toolCalls, ttft, usage, ev.Err
		}
	}
	return text.String(), toolCalls, ttft, usage, nil
}
