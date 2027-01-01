package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/cascade"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

var (
	setSTTProvider   = setting{"llm.stt.provider", "AIRECEPTIONIST_STT_PROVIDER", "provider"}
	setSTTBaseURL    = setting{"llm.stt.base_url", "AIRECEPTIONIST_STT_BASE_URL", "base-url"}
	setSTTModel      = setting{"llm.stt.model", "AIRECEPTIONIST_STT_MODEL", "model"}
	setSTTLanguage   = setting{"llm.stt.language", "AIRECEPTIONIST_STT_LANGUAGE", "language"}
	setSTTSampleRate = setting{"llm.stt.sample_rate", "AIRECEPTIONIST_STT_SAMPLE_RATE", "sample-rate"}
	setSTTAPIKeyEnv  = setting{"llm.stt.api_key_env", "AIRECEPTIONIST_STT_API_KEY_ENV", "api-key-env"}
	setSTTAPIKeyFile = setting{"llm.stt.api_key_file", "AIRECEPTIONIST_STT_API_KEY_FILE", "api-key-file"}
	setSTTTimeout    = setting{"llm.stt.timeout_seconds", "AIRECEPTIONIST_STT_TIMEOUT", "timeout"}

	setTTSProvider   = setting{"llm.tts.provider", "AIRECEPTIONIST_TTS_PROVIDER", "provider"}
	setTTSBaseURL    = setting{"llm.tts.base_url", "AIRECEPTIONIST_TTS_BASE_URL", "base-url"}
	setTTSModel      = setting{"llm.tts.model", "AIRECEPTIONIST_TTS_MODEL", "model"}
	setTTSVoice      = setting{"llm.tts.voice", "AIRECEPTIONIST_TTS_VOICE", "voice"}
	setTTSLanguage   = setting{"llm.tts.language", "AIRECEPTIONIST_TTS_LANGUAGE", "language"}
	setTTSSampleRate = setting{"llm.tts.sample_rate", "AIRECEPTIONIST_TTS_SAMPLE_RATE", "sample-rate"}
	setTTSAPIVersion = setting{"llm.tts.api_version", "AIRECEPTIONIST_TTS_API_VERSION", "api-version"}
	setTTSAPIKeyEnv  = setting{"llm.tts.api_key_env", "AIRECEPTIONIST_TTS_API_KEY_ENV", "api-key-env"}
	setTTSAPIKeyFile = setting{"llm.tts.api_key_file", "AIRECEPTIONIST_TTS_API_KEY_FILE", "api-key-file"}
	setTTSTimeout    = setting{"llm.tts.timeout_seconds", "AIRECEPTIONIST_TTS_TIMEOUT", "timeout"}
)

func resolveSTTConfig(flags *pflag.FlagSet, bcfg *config.BusinessConfig) (config.SpeechEndpointConfig, error) {
	var out config.SpeechEndpointConfig
	// 1. App config file
	if current.v.IsSet(setSTTProvider.key) {
		out.Provider = current.v.GetString(setSTTProvider.key)
	}
	if current.v.IsSet(setSTTBaseURL.key) {
		out.BaseURL = current.v.GetString(setSTTBaseURL.key)
	}
	if current.v.IsSet(setSTTModel.key) {
		out.Model = current.v.GetString(setSTTModel.key)
	}
	if current.v.IsSet(setSTTLanguage.key) {
		out.Language = current.v.GetString(setSTTLanguage.key)
	}
	if current.v.IsSet(setSTTSampleRate.key) {
		out.SampleRate = current.v.GetInt(setSTTSampleRate.key)
	}
	if current.v.IsSet(setSTTAPIKeyEnv.key) {
		out.APIKeyEnv = current.v.GetString(setSTTAPIKeyEnv.key)
	}
	if current.v.IsSet(setSTTAPIKeyFile.key) {
		out.APIKeyFile = current.v.GetString(setSTTAPIKeyFile.key)
	}
	if current.v.IsSet(setSTTTimeout.key) {
		out.TimeoutSeconds = current.v.GetFloat64(setSTTTimeout.key)
	}

	// 2. Per-business YAML
	if bcfg != nil && bcfg.LLM != nil && bcfg.LLM.STT != nil {
		s := bcfg.LLM.STT
		if s.Provider != "" {
			out.Provider = s.Provider
		}
		if s.BaseURL != "" {
			out.BaseURL = s.BaseURL
		}
		if s.Model != "" {
			out.Model = s.Model
		}
		if s.Language != "" {
			out.Language = s.Language
		}
		if s.SampleRate > 0 {
			out.SampleRate = s.SampleRate
		}
		if s.EndpointingMs > 0 {
			out.EndpointingMs = s.EndpointingMs
		}
		if s.UtteranceEndMs > 0 {
			out.UtteranceEndMs = s.UtteranceEndMs
		}
		if s.APIKeyEnv != "" {
			out.APIKeyEnv = s.APIKeyEnv
		}
		if s.APIKeyFile != "" {
			out.APIKeyFile = s.APIKeyFile
		}
		if s.TimeoutSeconds > 0 {
			out.TimeoutSeconds = s.TimeoutSeconds
		}
	}

	// 3. Environment variables
	if v, ok := os.LookupEnv(setSTTProvider.env); ok && strings.TrimSpace(v) != "" {
		out.Provider = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTBaseURL.env); ok && strings.TrimSpace(v) != "" {
		out.BaseURL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTModel.env); ok && strings.TrimSpace(v) != "" {
		out.Model = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTLanguage.env); ok && strings.TrimSpace(v) != "" {
		out.Language = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTSampleRate.env); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setSTTSampleRate.env, err)
		}
		out.SampleRate = n
	}
	if v, ok := os.LookupEnv(setSTTAPIKeyEnv.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyEnv = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTAPIKeyFile.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setSTTTimeout.env); ok && strings.TrimSpace(v) != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setSTTTimeout.env, err)
		}
		out.TimeoutSeconds = f
	}

	// 4. CLI flags
	if flags != nil {
		if flags.Changed(setSTTProvider.flag) {
			out.Provider, _ = flags.GetString(setSTTProvider.flag)
		}
		if flags.Changed(setSTTBaseURL.flag) {
			out.BaseURL, _ = flags.GetString(setSTTBaseURL.flag)
		}
		if flags.Changed(setSTTModel.flag) {
			out.Model, _ = flags.GetString(setSTTModel.flag)
		}
		if flags.Changed(setSTTLanguage.flag) {
			out.Language, _ = flags.GetString(setSTTLanguage.flag)
		}
		if flags.Changed(setSTTSampleRate.flag) {
			out.SampleRate, _ = flags.GetInt(setSTTSampleRate.flag)
		}
		if flags.Changed(setSTTAPIKeyEnv.flag) {
			out.APIKeyEnv, _ = flags.GetString(setSTTAPIKeyEnv.flag)
		}
		if flags.Changed(setSTTAPIKeyFile.flag) {
			out.APIKeyFile, _ = flags.GetString(setSTTAPIKeyFile.flag)
		}
		if flags.Changed(setSTTTimeout.flag) {
			out.TimeoutSeconds, _ = flags.GetFloat64(setSTTTimeout.flag)
		}
	}
	return out, nil
}

func resolveTTSConfig(flags *pflag.FlagSet, bcfg *config.BusinessConfig) (config.SpeechEndpointConfig, error) {
	var out config.SpeechEndpointConfig
	// 1. App config file
	if current.v.IsSet(setTTSProvider.key) {
		out.Provider = current.v.GetString(setTTSProvider.key)
	}
	if current.v.IsSet(setTTSBaseURL.key) {
		out.BaseURL = current.v.GetString(setTTSBaseURL.key)
	}
	if current.v.IsSet(setTTSModel.key) {
		out.Model = current.v.GetString(setTTSModel.key)
	}
	if current.v.IsSet(setTTSVoice.key) {
		out.Voice = current.v.GetString(setTTSVoice.key)
	}
	if current.v.IsSet(setTTSLanguage.key) {
		out.Language = current.v.GetString(setTTSLanguage.key)
	}
	if current.v.IsSet(setTTSSampleRate.key) {
		out.SampleRate = current.v.GetInt(setTTSSampleRate.key)
	}
	if current.v.IsSet(setTTSAPIVersion.key) {
		out.APIVersion = current.v.GetString(setTTSAPIVersion.key)
	}
	if current.v.IsSet(setTTSAPIKeyEnv.key) {
		out.APIKeyEnv = current.v.GetString(setTTSAPIKeyEnv.key)
	}
	if current.v.IsSet(setTTSAPIKeyFile.key) {
		out.APIKeyFile = current.v.GetString(setTTSAPIKeyFile.key)
	}
	if current.v.IsSet(setTTSTimeout.key) {
		out.TimeoutSeconds = current.v.GetFloat64(setTTSTimeout.key)
	}

	// 2. Per-business YAML
	if bcfg != nil && bcfg.LLM != nil && bcfg.LLM.TTS != nil {
		t := bcfg.LLM.TTS
		if t.Provider != "" {
			out.Provider = t.Provider
		}
		if t.BaseURL != "" {
			out.BaseURL = t.BaseURL
		}
		if t.Model != "" {
			out.Model = t.Model
		}
		if t.Voice != "" {
			out.Voice = t.Voice
		}
		if t.Language != "" {
			out.Language = t.Language
		}
		if t.SampleRate > 0 {
			out.SampleRate = t.SampleRate
		}
		if t.APIVersion != "" {
			out.APIVersion = t.APIVersion
		}
		if t.APIKeyEnv != "" {
			out.APIKeyEnv = t.APIKeyEnv
		}
		if t.APIKeyFile != "" {
			out.APIKeyFile = t.APIKeyFile
		}
		if t.TimeoutSeconds > 0 {
			out.TimeoutSeconds = t.TimeoutSeconds
		}
	}

	// 3. Environment variables
	if v, ok := os.LookupEnv(setTTSProvider.env); ok && strings.TrimSpace(v) != "" {
		out.Provider = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSBaseURL.env); ok && strings.TrimSpace(v) != "" {
		out.BaseURL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSModel.env); ok && strings.TrimSpace(v) != "" {
		out.Model = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSVoice.env); ok && strings.TrimSpace(v) != "" {
		out.Voice = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSLanguage.env); ok && strings.TrimSpace(v) != "" {
		out.Language = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSSampleRate.env); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setTTSSampleRate.env, err)
		}
		out.SampleRate = n
	}
	if v, ok := os.LookupEnv(setTTSAPIVersion.env); ok && strings.TrimSpace(v) != "" {
		out.APIVersion = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSAPIKeyEnv.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyEnv = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSAPIKeyFile.env); ok && strings.TrimSpace(v) != "" {
		out.APIKeyFile = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv(setTTSTimeout.env); ok && strings.TrimSpace(v) != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return out, fmt.Errorf("invalid %s: %w", setTTSTimeout.env, err)
		}
		out.TimeoutSeconds = f
	}

	// 4. CLI flags
	if flags != nil {
		if flags.Changed(setTTSProvider.flag) {
			out.Provider, _ = flags.GetString(setTTSProvider.flag)
		}
		if flags.Changed(setTTSBaseURL.flag) {
			out.BaseURL, _ = flags.GetString(setTTSBaseURL.flag)
		}
		if flags.Changed(setTTSModel.flag) {
			out.Model, _ = flags.GetString(setTTSModel.flag)
		}
		if flags.Changed(setTTSVoice.flag) {
			out.Voice, _ = flags.GetString(setTTSVoice.flag)
		}
		if flags.Changed(setTTSLanguage.flag) {
			out.Language, _ = flags.GetString(setTTSLanguage.flag)
		}
		if flags.Changed(setTTSSampleRate.flag) {
			out.SampleRate, _ = flags.GetInt(setTTSSampleRate.flag)
		}
		if flags.Changed(setTTSAPIVersion.flag) {
			out.APIVersion, _ = flags.GetString(setTTSAPIVersion.flag)
		}
		if flags.Changed(setTTSAPIKeyEnv.flag) {
			out.APIKeyEnv, _ = flags.GetString(setTTSAPIKeyEnv.flag)
		}
		if flags.Changed(setTTSAPIKeyFile.flag) {
			out.APIKeyFile, _ = flags.GetString(setTTSAPIKeyFile.flag)
		}
		if flags.Changed(setTTSTimeout.flag) {
			out.TimeoutSeconds, _ = flags.GetFloat64(setTTSTimeout.flag)
		}
	}
	return out, nil
}

func buildSTTAdapter(cfg config.SpeechEndpointConfig) (cascade.STT, error) {
	timeout := time.Duration(cfg.TimeoutSeconds * float64(time.Second))
	switch cfg.EffectiveSTTProvider() {
	case "openai":
		return cascade.NewOpenAISTT(cascade.SpeechConfig{
			BaseURL:    cfg.BaseURL,
			Model:      cfg.Model,
			APIKeyEnv:  cfg.APIKeyEnv,
			APIKeyFile: cfg.APIKeyFile,
			Timeout:    timeout,
		})
	case "deepgram":
		return cascade.NewDeepgramSTT(cascade.DeepgramConfig{
			BaseURL:        cfg.BaseURL,
			Model:          cfg.Model,
			Language:       cfg.Language,
			SampleRate:     cfg.SampleRate,
			EndpointingMs:  cfg.EndpointingMs,
			UtteranceEndMs: cfg.UtteranceEndMs,
			APIKeyEnv:      cfg.APIKeyEnv,
			APIKeyFile:     cfg.APIKeyFile,
			Timeout:        timeout,
		})
	default:
		return nil, fmt.Errorf("unsupported stt provider %q (want openai or deepgram)", cfg.Provider)
	}
}

func buildTTSAdapter(cfg config.SpeechEndpointConfig, fallbackVoice string) (cascade.TTS, error) {
	timeout := time.Duration(cfg.TimeoutSeconds * float64(time.Second))
	voice := strings.TrimSpace(cfg.Voice)
	if voice == "" {
		voice = fallbackVoice
	}
	switch cfg.EffectiveTTSProvider() {
	case "openai":
		return cascade.NewOpenAITTS(cascade.SpeechConfig{
			BaseURL:    cfg.BaseURL,
			Model:      cfg.Model,
			Voice:      voice,
			APIKeyEnv:  cfg.APIKeyEnv,
			APIKeyFile: cfg.APIKeyFile,
			Timeout:    timeout,
		})
	case "elevenlabs":
		return cascade.NewElevenLabsTTS(cascade.ElevenLabsConfig{
			BaseURL:    cfg.BaseURL,
			Model:      cfg.Model,
			VoiceID:    voice,
			SampleRate: cfg.SampleRate,
			APIKeyEnv:  cfg.APIKeyEnv,
			APIKeyFile: cfg.APIKeyFile,
			Timeout:    timeout,
		})
	case "cartesia":
		return cascade.NewCartesiaTTS(cascade.CartesiaConfig{
			BaseURL:    cfg.BaseURL,
			Model:      cfg.Model,
			VoiceID:    voice,
			Language:   cfg.Language,
			SampleRate: cfg.SampleRate,
			APIVersion: cfg.APIVersion,
			APIKeyEnv:  cfg.APIKeyEnv,
			APIKeyFile: cfg.APIKeyFile,
			Timeout:    timeout,
		})
	default:
		return nil, fmt.Errorf("unsupported tts provider %q (want openai, elevenlabs, or cartesia)", cfg.Provider)
	}
}

func loadOptionalBusiness(cmd *cobra.Command) (*config.BusinessConfig, int) {
	business, _ := cmd.Flags().GetString("business")
	if !cmd.Flags().Changed("business") {
		if v, ok := lookup(setBusiness); ok {
			business = v
		}
	}
	if business == "" {
		return nil, 0
	}
	paths := configPaths(resolveConfigDir(cmd), business)
	if len(paths) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "business config %q not found in %s\n", business, resolveConfigDir(cmd))
		return nil, 2
	}
	bcfg, err := config.Load(paths[0])
	if err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), err)
		return nil, 1
	}
	return bcfg, 0
}

func newSTTCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "stt",
		Short: "Speech-to-text adapter utilities",
		RunE: func(cmd *cobra.Command, args []string) error {
			return &exitError{code: 2, msg: "usage: aireceptionist stt test --file in.wav [flags]"}
		},
	}
	testCmd := &cobra.Command{
		Use:     "test",
		Short:   "Transcribe a WAV file using the configured STT adapter and report latency",
		Example: "  aireceptionist stt test --provider deepgram --file sample.wav",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runSTTTest(cmd))
		},
	}
	businessFlags(testCmd.Flags())
	testCmd.Flags().String("file", "", "Input 16-bit PCM WAV file path (required)")
	testCmd.Flags().String("provider", "", "STT provider: openai or deepgram (env AIRECEPTIONIST_STT_PROVIDER)")
	testCmd.Flags().String("base-url", "", "Custom STT endpoint base URL (env AIRECEPTIONIST_STT_BASE_URL)")
	testCmd.Flags().String("model", "", "STT model name (env AIRECEPTIONIST_STT_MODEL)")
	testCmd.Flags().String("language", "", "Language code, e.g. en or multi (env AIRECEPTIONIST_STT_LANGUAGE)")
	testCmd.Flags().Int("sample-rate", 0, "Sample rate in Hz (default 24000)")
	testCmd.Flags().String("api-key-env", "", "Environment variable holding API key (env AIRECEPTIONIST_STT_API_KEY_ENV)")
	testCmd.Flags().String("api-key-file", "", "File holding API key (env AIRECEPTIONIST_STT_API_KEY_FILE)")
	testCmd.Flags().Float64("timeout", 0, "Timeout in seconds (env AIRECEPTIONIST_STT_TIMEOUT)")
	c.AddCommand(testCmd)
	return c
}

func runSTTTest(cmd *cobra.Command) int {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()

	inFile, _ := cmd.Flags().GetString("file")
	if strings.TrimSpace(inFile) == "" {
		fmt.Fprintln(errOut, "--file is required")
		return 2
	}
	raw, err := os.ReadFile(inFile)
	if err != nil {
		fmt.Fprintf(errOut, "read %s: %v\n", inFile, err)
		return 1
	}
	pcm, err := cascade.ReadWAVToPCM24k(raw)
	if err != nil {
		fmt.Fprintf(errOut, "decode %s: %v\n", inFile, err)
		return 1
	}

	bcfg, code := loadOptionalBusiness(cmd)
	if code != 0 {
		return code
	}
	cfg, err := resolveSTTConfig(cmd.Flags(), bcfg)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	stt, err := buildSTTAdapter(cfg)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}

	baseDisplay := cfg.BaseURL
	if baseDisplay == "" {
		baseDisplay = "(provider default)"
	}
	fmt.Fprintf(out, "STT Provider: %s | Model: %s | Base URL: %s\n", cfg.EffectiveSTTProvider(), cfg.Model, baseDisplay)

	ctx := context.Background()
	start := time.Now()
	var ttft time.Duration
	var transcript string

	if streamSTT, ok := stt.(cascade.StreamingSTT); ok {
		stream, err := streamSTT.OpenStream(ctx)
		if err != nil {
			fmt.Fprintln(errOut, "STT error:", err)
			return 1
		}
		defer stream.Close()

		const chunkBytes = 4800
		for off := 0; off < len(pcm); off += chunkBytes {
			end := off + chunkBytes
			if end > len(pcm) {
				end = len(pcm)
			}
			if err := stream.SendAudio(ctx, pcm[off:end]); err != nil {
				fmt.Fprintln(errOut, "STT send error:", err)
				return 1
			}
		}
		_ = stream.Finalize(ctx)

		var parts []string
		var lastInterim string
		for ev := range stream.Events() {
			switch ev.Type {
			case cascade.STTEventInterim:
				if ttft == 0 && strings.TrimSpace(ev.Text) != "" {
					ttft = time.Since(start)
				}
				if strings.TrimSpace(ev.Text) != "" {
					lastInterim = strings.TrimSpace(ev.Text)
				}
			case cascade.STTEventFinal:
				if ttft == 0 && strings.TrimSpace(ev.Text) != "" {
					ttft = time.Since(start)
				}
				if t := strings.TrimSpace(ev.Text); t != "" {
					parts = append(parts, t)
				}
				if ev.SpeechFinal && len(parts) > 0 {
					goto doneStream
				}
			case cascade.STTEventUtteranceEnd:
				if len(parts) > 0 {
					goto doneStream
				}
			case cascade.STTEventError:
				fmt.Fprintln(errOut, "STT error:", ev.Err)
				return 1
			}
		}
	doneStream:
		if len(parts) > 0 {
			transcript = strings.Join(parts, " ")
		} else {
			transcript = lastInterim
		}
	} else {
		transcript, err = stt.Transcribe(ctx, pcm)
		if err != nil {
			fmt.Fprintln(errOut, "STT error:", err)
			return 1
		}
		ttft = time.Since(start)
	}

	total := time.Since(start)
	fmt.Fprintf(out, "Transcript: %s\n", transcript)
	fmt.Fprintf(out, "TTFT: %s | Total: %s\n", ttft.Round(time.Millisecond), total.Round(time.Millisecond))
	return 0
}

func newTTSCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "tts",
		Short: "Text-to-speech adapter utilities",
		RunE: func(cmd *cobra.Command, args []string) error {
			return &exitError{code: 2, msg: "usage: aireceptionist tts test --text \"Hello\" --out sample.wav [flags]"}
		},
	}
	testCmd := &cobra.Command{
		Use:     "test",
		Short:   "Synthesize text using the configured TTS adapter, write a WAV file, and report latency",
		Example: "  aireceptionist tts test --provider cartesia --voice VOICE_ID --text \"Hello!\" --out sample.wav",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit(runTTSTest(cmd))
		},
	}
	businessFlags(testCmd.Flags())
	testCmd.Flags().String("text", "Thank you for calling. How can I help you today?", "Text to synthesize")
	testCmd.Flags().String("out", "sample.wav", "Output WAV file path")
	testCmd.Flags().String("provider", "", "TTS provider: openai, elevenlabs, or cartesia (env AIRECEPTIONIST_TTS_PROVIDER)")
	testCmd.Flags().String("base-url", "", "Custom TTS endpoint base URL (env AIRECEPTIONIST_TTS_BASE_URL)")
	testCmd.Flags().String("model", "", "TTS model name (env AIRECEPTIONIST_TTS_MODEL)")
	testCmd.Flags().String("voice", "", "Voice name or voice_id (env AIRECEPTIONIST_TTS_VOICE)")
	testCmd.Flags().String("language", "", "Language code, e.g. en (env AIRECEPTIONIST_TTS_LANGUAGE)")
	testCmd.Flags().Int("sample-rate", 0, "Sample rate in Hz (default 24000)")
	testCmd.Flags().String("api-version", "", "Cartesia API version header (env AIRECEPTIONIST_TTS_API_VERSION)")
	testCmd.Flags().String("api-key-env", "", "Environment variable holding API key (env AIRECEPTIONIST_TTS_API_KEY_ENV)")
	testCmd.Flags().String("api-key-file", "", "File holding API key (env AIRECEPTIONIST_TTS_API_KEY_FILE)")
	testCmd.Flags().Float64("timeout", 0, "Timeout in seconds (env AIRECEPTIONIST_TTS_TIMEOUT)")
	c.AddCommand(testCmd)
	return c
}

func runTTSTest(cmd *cobra.Command) int {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()

	text, _ := cmd.Flags().GetString("text")
	if strings.TrimSpace(text) == "" {
		fmt.Fprintln(errOut, "--text must not be empty")
		return 2
	}
	outPath, _ := cmd.Flags().GetString("out")
	if strings.TrimSpace(outPath) == "" {
		fmt.Fprintln(errOut, "--out is required")
		return 2
	}

	bcfg, code := loadOptionalBusiness(cmd)
	if code != 0 {
		return code
	}
	cfg, err := resolveTTSConfig(cmd.Flags(), bcfg)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	fallbackVoice := ""
	if bcfg != nil {
		fallbackVoice = bcfg.Voice.VoiceID
	}
	tts, err := buildTTSAdapter(cfg, fallbackVoice)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}

	baseDisplay := cfg.BaseURL
	if baseDisplay == "" {
		baseDisplay = "(provider default)"
	}
	fmt.Fprintf(out, "TTS Provider: %s | Model: %s | Base URL: %s\n", cfg.EffectiveTTSProvider(), cfg.Model, baseDisplay)

	start := time.Now()
	var ttfb time.Duration
	var pcmBuf bytes.Buffer
	err = tts.Synthesize(context.Background(), text, cfg.Voice, func(pcm []byte) error {
		if ttfb == 0 && len(pcm) > 0 {
			ttfb = time.Since(start)
		}
		pcmBuf.Write(pcm)
		return nil
	})
	if err != nil {
		fmt.Fprintln(errOut, "TTS error:", err)
		return 1
	}
	total := time.Since(start)

	wav := cascade.WrapWAV24kMono(pcmBuf.Bytes())
	if err := os.WriteFile(outPath, wav, 0o600); err != nil {
		fmt.Fprintf(errOut, "write %s: %v\n", outPath, err)
		return 1
	}
	durationSec := float64(pcmBuf.Len()) / (24000.0 * 2.0)
	fmt.Fprintf(out, "Wrote %s (%d PCM bytes, %.2fs audio)\n", outPath, pcmBuf.Len(), durationSec)
	fmt.Fprintf(out, "TTFB: %s | Total: %s\n", ttfb.Round(time.Millisecond), total.Round(time.Millisecond))
	return 0
}
