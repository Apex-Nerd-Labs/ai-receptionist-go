package llm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ProviderRealtime  = "realtime"
	ProviderOpenAI    = "openai"
	ProviderAnthropic = "anthropic"

	DefaultTimeout          = 60 * time.Second
	DefaultAnthropicMaxTok  = 1024
	DefaultMaxRetries       = 2
	DefaultRetryBaseBackoff = 250 * time.Millisecond
)

// Config holds connection and generation settings for a generic LLM provider.
type Config struct {
	Provider    string
	BaseURL     string
	Model       string
	APIKey      string
	APIKeyEnv   string
	APIKeyFile  string
	Timeout     time.Duration
	MaxTokens   int
	Temperature *float64
	MaxRetries  int
	BaseBackoff time.Duration
	Headers     map[string]string
	HTTPClient  *http.Client
}

// ResolveAPIKey loads the API key using the priority:
//  1. cfg.APIKey (if explicitly set in memory)
//  2. cfg.APIKeyFile (trimmed file contents, e.g. under secrets/)
//  3. cfg.APIKeyEnv (environment variable)
//  4. Provider default environment variable (OPENAI_API_KEY / ANTHROPIC_API_KEY)
//
// An empty key is returned with nil error for endpoints that do not require
// authentication (e.g. local Ollama or LM Studio).
func ResolveAPIKey(cfg Config) (string, error) {
	if k := strings.TrimSpace(cfg.APIKey); k != "" {
		return k, nil
	}
	if p := strings.TrimSpace(cfg.APIKeyFile); p != "" {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read api_key_file %q: %w", p, err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	if env := strings.TrimSpace(cfg.APIKeyEnv); env != "" {
		return strings.TrimSpace(os.Getenv(env)), nil
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case ProviderOpenAI:
		return strings.TrimSpace(os.Getenv("OPENAI_API_KEY")), nil
	case ProviderAnthropic:
		return strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")), nil
	default:
		return "", nil
	}
}

var (
	bearerPattern = regexp.MustCompile("(?i)(Bearer\\s+)[^\\s\"',;]+")
	apiKeyHdrPat  = regexp.MustCompile("(?i)((?:x-api-key|api[_-]?key)[\"']?\\s*[:=]\\s*[\"']?)[^\\s\"',;]+")
	skKeyPattern  = regexp.MustCompile("\\bsk-[A-Za-z0-9_\\-]{8,}\\b")
)

// Redact replaces any explicit secret values as well as common API key header
// patterns in s with "[REDACTED]" so credentials never leak into logs or errors.
func Redact(s string, secrets ...string) string {
	out := s
	for _, sec := range secrets {
		sec = strings.TrimSpace(sec)
		if sec != "" {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	out = bearerPattern.ReplaceAllString(out, "1[REDACTED]")
	out = apiKeyHdrPat.ReplaceAllString(out, "1[REDACTED]")
	out = skKeyPattern.ReplaceAllString(out, "[REDACTED]")
	return out
}

// RedactError wraps err so its Error() string never exposes secrets.
func RedactError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	redacted := Redact(orig, secrets...)
	if redacted == orig {
		return err
	}
	return &redactedError{msg: redacted, cause: err}
}

type redactedError struct {
	msg   string
	cause error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.cause }

// New constructs a Provider for cfg.Provider ("openai" or "anthropic").
func New(cfg Config) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case ProviderOpenAI:
		return NewOpenAI(cfg)
	case ProviderAnthropic:
		return NewAnthropic(cfg)
	default:
		return nil, fmt.Errorf("unsupported llm provider %q (want %q or %q)", cfg.Provider, ProviderOpenAI, ProviderAnthropic)
	}
}

func normalizedDefaults(cfg Config) (timeout time.Duration, maxRetries int, baseBackoff time.Duration) {
	timeout = cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	maxRetries = cfg.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	baseBackoff = cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultRetryBaseBackoff
	}
	return timeout, maxRetries, baseBackoff
}

// isRetryable returns true for HTTP 429, 5xx, and transient network errors.
func isRetryable(err error, status int) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if status == http.StatusTooManyRequests || (status >= 500 && status <= 599) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func parseRetryAfter(h http.Header) (time.Duration, bool) {
	if h == nil {
		return 0, false
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func retryLoop[T any](
	ctx context.Context,
	maxRetries int,
	baseBackoff time.Duration,
	secret string,
	extractStatus func(error) (int, http.Header),
	fn func(ctx context.Context) (T, error),
) (T, error) {
	var zero T
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		res, err := fn(ctx)
		if err == nil {
			return res, nil
		}
		lastErr = err
		status, hdr := extractStatus(err)
		if attempt == maxRetries || !isRetryable(err, status) {
			return zero, RedactError(err, secret)
		}
		delay := time.Duration(float64(baseBackoff) * math.Pow(2, float64(attempt)))
		if ra, ok := parseRetryAfter(hdr); ok && ra < 30*time.Second {
			delay = ra
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return zero, ctx.Err()
		case <-t.C:
		}
	}
	return zero, RedactError(lastErr, secret)
}
