// Package messaging delivers caller messages to file, webhook and email
// channels, mirroring upstream receptionist/messaging.
package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
)

// Message is a caller message.
type Message struct {
	CallerName     string `json:"caller_name"`
	CallbackNumber string `json:"callback_number"`
	Message        string `json:"message"`
	BusinessName   string `json:"business_name"`
	Timestamp      string `json:"timestamp"`
}

// Context carries auxiliary info for call-end dispatch.
type Context struct {
	TranscriptJSONPath     string `json:"transcript_json_path,omitempty"`
	TranscriptMarkdownPath string `json:"transcript_markdown_path,omitempty"`
	TranscriptText         string `json:"-"`
	RecordingURL           string `json:"recording_url,omitempty"`
	CallID                 string `json:"call_id,omitempty"`
	BusinessName           string `json:"business_name,omitempty"`
}

// Channel delivers a message.
type Channel interface {
	Name() string
	Deliver(ctx context.Context, m Message, c Context) error
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// FileChannel writes messages as JSON files.
type FileChannel struct{ Dir string }

func (f *FileChannel) Name() string { return "file" }

func (f *FileChannel) Deliver(_ context.Context, m Message, _ Context) error {
	if err := os.MkdirAll(f.Dir, 0o755); err != nil {
		return err
	}
	name := fmt.Sprintf("message_%s_%s.json", time.Now().UTC().Format("20060102_150405_000000"), randHex(4))
	return writeJSONAtomic(filepath.Join(f.Dir, name), m)
}

// RetryPolicy controls exponential backoff.
type RetryPolicy struct {
	MaxAttempts  int
	InitialDelay time.Duration
	Factor       float64
}

// DefaultRetry is 3 attempts, 1s initial, factor 2.
var DefaultRetry = RetryPolicy{MaxAttempts: 3, InitialDelay: time.Second, Factor: 2}

type retryAfterError struct {
	err   error
	after time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

// PermanentError marks an error that must not be retried.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Sleep is overridable in tests.
var Sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Retry runs fn with backoff.
func Retry(ctx context.Context, p RetryPolicy, fn func() error) error {
	delay := p.InitialDelay
	var last error
	for attempt := 1; attempt <= p.MaxAttempts; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		last = err
		var perm *PermanentError
		if errors.As(err, &perm) || attempt == p.MaxAttempts {
			return err
		}
		wait := delay
		var ra *retryAfterError
		if errors.As(err, &ra) && ra.after > 0 {
			wait = ra.after
			if wait > 60*time.Second {
				wait = 60 * time.Second
			}
		}
		if err := Sleep(ctx, wait); err != nil {
			return last
		}
		delay = time.Duration(float64(delay) * p.Factor)
	}
	return last
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid url>"
	}
	u.RawQuery = ""
	u.User = nil
	return u.String()
}

// WebhookChannel POSTs {"message":..., "context":...} with retries.
type WebhookChannel struct {
	URL     string
	Headers map[string]string
	Policy  RetryPolicy
	Client  *http.Client
}

func (w *WebhookChannel) Name() string { return "webhook" }

func (w *WebhookChannel) Deliver(ctx context.Context, m Message, c Context) error {
	body, _ := json.Marshal(map[string]any{"message": m, "context": c})
	cl := w.Client
	if cl == nil {
		cl = &http.Client{Timeout: 10 * time.Second}
	}
	p := w.Policy
	if p.MaxAttempts == 0 {
		p = DefaultRetry
	}
	return Retry(ctx, p, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
		if err != nil {
			return &PermanentError{err}
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range w.Headers {
			req.Header.Set(k, v)
		}
		resp, err := cl.Do(req)
		if err != nil {
			return fmt.Errorf("webhook POST %s: %w", redactURL(w.URL), err)
		}
		resp.Body.Close()
		switch {
		case resp.StatusCode == 408 || resp.StatusCode == 425 || resp.StatusCode == 429:
			e := fmt.Errorf("HTTP %d from %s", resp.StatusCode, redactURL(w.URL))
			if ra := parseRetryAfter(resp.Header.Get("Retry-After")); ra > 0 {
				return &retryAfterError{err: e, after: ra}
			}
			return e
		case resp.StatusCode >= 400 && resp.StatusCode < 500:
			return &PermanentError{fmt.Errorf("HTTP %d from %s", resp.StatusCode, redactURL(w.URL))}
		case resp.StatusCode >= 500:
			return fmt.Errorf("HTTP %d from %s", resp.StatusCode, redactURL(w.URL))
		}
		return nil
	})
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
		return time.Duration(f * float64(time.Second))
	}
	return 0
}

// MessageEmailBuilder builds the email for a message channel delivery.
type MessageEmailBuilder func(to []string, m Message, c Context, includeTranscript, includeRecording bool) email.Message

// EmailChannel sends a message by email.
type EmailChannel struct {
	To                   []string
	From                 string
	Sender               email.Sender
	IncludeTranscript    bool
	IncludeRecordingLink bool
	Build                MessageEmailBuilder
	Policy               RetryPolicy
}

func (e *EmailChannel) Name() string { return "email" }

func (e *EmailChannel) Deliver(ctx context.Context, m Message, c Context) error {
	msg := e.Build(e.To, m, c, e.IncludeTranscript, e.IncludeRecordingLink)
	p := e.Policy
	if p.MaxAttempts == 0 {
		p = DefaultRetry
	}
	return Retry(ctx, p, func() error { return e.Sender.Send(ctx, msg) })
}

// Attempt records one failed delivery attempt.
type Attempt struct {
	Attempt     int    `json:"attempt"`
	ErrorType   string `json:"error_type"`
	ErrorDetail string `json:"error_detail"`
	At          string `json:"at"`
}

var slugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// FailuresDir resolves where failure records go.
func FailuresDir(channels []config.MessageChannel, business string) string {
	for _, ch := range channels {
		if ch.Type == "file" {
			return filepath.Join(ch.FilePath, ".failures")
		}
	}
	slug := strings.Trim(strings.ToLower(slugRe.ReplaceAllString(business, "-")), "-")
	if slug == "" {
		slug = "unknown"
	}
	abs, _ := filepath.Abs(filepath.Join("messages", slug, ".failures"))
	return abs
}

// RecordFailure writes a failure record.
func RecordFailure(dir, channel string, m Message, c Context, attempts []Attempt) error {
	name := fmt.Sprintf("%s_%s.json", time.Now().UTC().Format("20060102_150405_000000"), channel)
	return writeJSONAtomic(filepath.Join(dir, name), map[string]any{
		"failed_at": time.Now().UTC().Format(time.RFC3339Nano),
		"channel":   channel,
		"message":   m,
		"context":   c,
		"attempts":  attempts,
	})
}

// Dispatcher fans a message out to channels.
type Dispatcher struct {
	Channels     []ChannelConfig
	BusinessName string
	FailuresDir  string
	Logger       *slog.Logger

	wg sync.WaitGroup
}

// ChannelConfig pairs a channel type name with its implementation.
type ChannelConfig struct {
	Type    string
	Channel Channel
}

// Dispatch delivers a message: one channel synchronously (file > webhook >
// email), the rest in the background. skipEmail omits email channels.
func (d *Dispatcher) Dispatch(ctx context.Context, m Message, c Context, skipEmail bool) error {
	if m.Timestamp == "" {
		m.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	var active []ChannelConfig
	for _, ch := range d.Channels {
		if skipEmail && ch.Type == "email" {
			continue
		}
		active = append(active, ch)
	}
	if len(active) == 0 {
		return nil
	}
	syncIdx := 0
	for _, pref := range []string{"file", "webhook", "email"} {
		found := false
		for i, ch := range active {
			if ch.Type == pref {
				syncIdx, found = i, true
				break
			}
		}
		if found {
			break
		}
	}
	if err := active[syncIdx].Channel.Deliver(ctx, m, c); err != nil {
		return err
	}
	for i, ch := range active {
		if i == syncIdx {
			continue
		}
		ch := ch
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			bg := context.WithoutCancel(ctx)
			if err := ch.Channel.Deliver(bg, m, c); err != nil {
				d.log().Error("background dispatch failed", "channel", ch.Type, "err", err)
				att := []Attempt{{Attempt: 1, ErrorType: "error", ErrorDetail: err.Error(), At: time.Now().UTC().Format(time.RFC3339Nano)}}
				if werr := RecordFailure(d.FailuresDir, ch.Type, m, c, att); werr != nil {
					d.log().Error("could not write failure record", "err", werr)
				}
			}
		}()
	}
	return nil
}

// Wait blocks until background deliveries finish.
func (d *Dispatcher) Wait() { d.wg.Wait() }

func (d *Dispatcher) log() *slog.Logger {
	if d.Logger != nil {
		return d.Logger
	}
	return slog.Default()
}
