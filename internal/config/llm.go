package config

import (
	"net/url"
	"os"
	"strings"
)

// SpeechEndpointConfig configures an OpenAI-compatible STT or TTS endpoint
// used when llm.provider is "openai" or "anthropic" (cascaded voice pipeline).
type SpeechEndpointConfig struct {
	BaseURL        string  `yaml:"base_url"`
	Model          string  `yaml:"model"`
	Voice          string  `yaml:"voice"`
	APIKeyEnv      string  `yaml:"api_key_env"`
	APIKeyFile     string  `yaml:"api_key_file"`
	TimeoutSeconds float64 `yaml:"timeout_seconds"`
}

// LLMConfig configures the LLM provider for a business.
// When omitted or when provider is "realtime", the receptionist uses the
// default OpenAI Realtime speech-to-speech pipeline.
type LLMConfig struct {
	Provider       string                `yaml:"provider"`
	BaseURL        string                `yaml:"base_url"`
	Model          string                `yaml:"model"`
	APIKeyEnv      string                `yaml:"api_key_env"`
	APIKeyFile     string                `yaml:"api_key_file"`
	TimeoutSeconds float64               `yaml:"timeout_seconds"`
	MaxTokens      int                   `yaml:"max_tokens"`
	Temperature    *float64              `yaml:"temperature"`
	MaxRetries     *int                  `yaml:"max_retries"`
	Headers        map[string]string     `yaml:"headers"`
	STT            *SpeechEndpointConfig `yaml:"stt"`
	TTS            *SpeechEndpointConfig `yaml:"tts"`
}

// EffectiveProvider returns the normalized provider name ("realtime", "openai",
// or "anthropic"), defaulting to "realtime".
func (l *LLMConfig) EffectiveProvider() string {
	if l == nil {
		return "realtime"
	}
	p := strings.ToLower(strings.TrimSpace(l.Provider))
	if p == "" {
		return "realtime"
	}
	return p
}

// EffectiveMaxRetries returns the configured retry count or the default (2).
func (l *LLMConfig) EffectiveMaxRetries() int {
	if l == nil || l.MaxRetries == nil {
		return 2
	}
	return *l.MaxRetries
}

func validateHTTPURL(field, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cerr("%s must be a valid http:// or https:// URL, got %q", field, raw)
	}
	return nil
}

func (c *BusinessConfig) validateLLM() error {
	if c.LLM == nil {
		return nil
	}
	l := c.LLM
	p := l.EffectiveProvider()
	if !oneOf(p, "realtime", "openai", "anthropic") {
		return cerr("llm.provider must be realtime, openai, or anthropic (got %q)", l.Provider)
	}
	if err := validateHTTPURL("llm.base_url", l.BaseURL); err != nil {
		return err
	}
	if l.TimeoutSeconds < 0 {
		return cerr("llm.timeout_seconds must be >= 0")
	}
	if l.MaxTokens < 0 {
		return cerr("llm.max_tokens must be >= 0")
	}
	if l.MaxRetries != nil && *l.MaxRetries < 0 {
		return cerr("llm.max_retries must be >= 0")
	}
	if l.Temperature != nil {
		maxT := 2.0
		if p == "anthropic" {
			maxT = 1.0
		}
		if *l.Temperature < 0 || *l.Temperature > maxT {
			return cerr("llm.temperature must be between 0 and %.0f for %s", maxT, p)
		}
	}
	if p == "openai" || p == "anthropic" {
		if strings.TrimSpace(l.Model) == "" {
			return cerr("llm.model is required when llm.provider is %q", p)
		}
		if strings.TrimSpace(l.APIKeyFile) != "" && strings.TrimSpace(l.APIKeyEnv) != "" {
			c.Warnings = append(c.Warnings, "llm: both api_key_file and api_key_env are set; api_key_file takes precedence")
		}
		if f := strings.TrimSpace(l.APIKeyFile); f != "" {
			if _, err := os.Stat(f); err != nil {
				c.Warnings = append(c.Warnings, "llm.api_key_file "+f+" does not exist yet")
			}
		} else if env := strings.TrimSpace(l.APIKeyEnv); env != "" {
			if strings.TrimSpace(os.Getenv(env)) == "" {
				c.Warnings = append(c.Warnings, "llm.api_key_env "+env+" is not set in the current environment")
			}
		}
	}
	if l.STT != nil {
		if err := validateHTTPURL("llm.stt.base_url", l.STT.BaseURL); err != nil {
			return err
		}
		if l.STT.TimeoutSeconds < 0 {
			return cerr("llm.stt.timeout_seconds must be >= 0")
		}
	}
	if l.TTS != nil {
		if err := validateHTTPURL("llm.tts.base_url", l.TTS.BaseURL); err != nil {
			return err
		}
		if l.TTS.TimeoutSeconds < 0 {
			return cerr("llm.tts.timeout_seconds must be >= 0")
		}
	}
	return nil
}
