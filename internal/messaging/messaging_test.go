package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
)

func init() {
	Sleep = func(context.Context, time.Duration) error { return nil }
}

var fast = RetryPolicy{MaxAttempts: 3, InitialDelay: time.Millisecond, Factor: 2}

func sample() Message {
	return Message{CallerName: "Jane", CallbackNumber: "555-0100", Message: "Call me", BusinessName: "Acme"}
}

func TestFileChannelWritesJSON(t *testing.T) {
	dir := t.TempDir()
	if err := (&FileChannel{Dir: filepath.Join(dir, "m")}).Deliver(context.Background(), sample(), Context{}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "m", "message_*.json"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	var got Message
	b, _ := os.ReadFile(files[0])
	if err := json.Unmarshal(b, &got); err != nil || got.CallerName != "Jane" {
		t.Fatalf("bad file: %s %v", b, err)
	}
}

func TestWebhookRetries5xxThenSucceeds(t *testing.T) {
	var n atomic.Int32
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "abc" {
			t.Errorf("missing custom header")
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	w := &WebhookChannel{URL: srv.URL, Headers: map[string]string{"X-Token": "abc"}, Policy: fast}
	if err := w.Deliver(context.Background(), sample(), Context{CallID: "c1"}); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Errorf("attempts = %d", n.Load())
	}
	if _, ok := gotBody["message"]; !ok {
		t.Errorf("body missing message: %v", gotBody)
	}
}

func TestWebhook429RetryAfter(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	if err := (&WebhookChannel{URL: srv.URL, Policy: fast}).Deliver(context.Background(), sample(), Context{}); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 2 {
		t.Errorf("attempts = %d", n.Load())
	}
}

func TestWebhook400NotRetried(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(400)
	}))
	defer srv.Close()
	err := (&WebhookChannel{URL: srv.URL, Policy: fast}).Deliver(context.Background(), sample(), Context{})
	var perm *PermanentError
	if !errors.As(err, &perm) {
		t.Fatalf("expected permanent error, got %v", err)
	}
	if n.Load() != 1 {
		t.Errorf("attempts = %d", n.Load())
	}
}

type failingChannel struct{ n atomic.Int32 }

func (f *failingChannel) Name() string { return "webhook" }
func (f *failingChannel) Deliver(context.Context, Message, Context) error {
	f.n.Add(1)
	return errors.New("boom")
}

func TestDispatcherFileSyncBackgroundFailureRecorded(t *testing.T) {
	dir := t.TempDir()
	fail := &failingChannel{}
	d := &Dispatcher{BusinessName: "Acme", FailuresDir: filepath.Join(dir, ".failures"), Channels: []ChannelConfig{
		{Type: "webhook", Channel: fail},
		{Type: "file", Channel: &FileChannel{Dir: filepath.Join(dir, "m")}},
	}}
	if err := d.Dispatch(context.Background(), sample(), Context{CallID: "c1"}, false); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "m", "message_*.json"))
	if len(files) != 1 {
		t.Fatalf("file channel should be synchronous, got %d files", len(files))
	}
	d.Wait()
	recs, _ := filepath.Glob(filepath.Join(dir, ".failures", "*"))
	if len(recs) == 0 {
		t.Fatalf("expected failure record")
	}
}

func TestDispatcherSkipEmail(t *testing.T) {
	dir := t.TempDir()
	mem := &email.MemorySender{}
	d := &Dispatcher{Channels: []ChannelConfig{
		{Type: "file", Channel: &FileChannel{Dir: dir}},
		{Type: "email", Channel: &EmailChannel{To: []string{"a@example.com"}, Sender: mem, Policy: fast,
			Build: func(to []string, m Message, c Context, it, ir bool) email.Message {
				return email.Message{To: to, Subject: "msg", Text: m.Message}
			}}},
	}}
	if err := d.Dispatch(context.Background(), sample(), Context{}, true); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	if len(mem.Messages()) != 0 {
		t.Fatal("email should be skipped")
	}
	if err := d.Dispatch(context.Background(), sample(), Context{}, false); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	if len(mem.Messages()) != 1 {
		t.Fatalf("email deliveries = %d", len(mem.Messages()))
	}
}

var _ = sync.Mutex{}
