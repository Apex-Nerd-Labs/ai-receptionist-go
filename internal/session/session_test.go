package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

type harness struct {
	call   *Call
	model  *realtime.MockSession
	tr     *telephony.MockTransport
	sender *email.MemorySender
	dir    string
	done   chan error
	cancel context.CancelFunc
	n      int
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func newHarness(t *testing.T, mutate func(*config.BusinessConfig)) *harness {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Messages.Channels = []config.MessageChannel{{Type: "file", FilePath: filepath.Join(dir, "messages")}, {Type: "email", To: []string{"staff@example.com"}}}
	cfg.Email = &config.EmailConfig{From: "r@example.com", Triggers: config.EmailTriggers{OnCallEnd: true}}
	cfg.Transcripts = &config.TranscriptsConfig{Enabled: true, Storage: config.TranscriptStorageConfig{Type: "local", Path: filepath.Join(dir, "transcripts")}, Formats: []string{"json", "markdown"}}
	if mutate != nil {
		mutate(cfg)
	}
	h := &harness{dir: dir, sender: &email.MemorySender{}, tr: telephony.NewMockTransport("+15551230000"), done: make(chan error, 1)}
	dialer := &realtime.MockDialer{}
	disp := &messaging.Dispatcher{BusinessName: cfg.Business.Name, FailuresDir: filepath.Join(dir, "messages", ".failures")}
	for _, ch := range cfg.Messages.Channels {
		if ch.Type == "file" {
			disp.Channels = append(disp.Channels, messaging.ChannelConfig{Type: "file", Channel: &messaging.FileChannel{Dir: ch.FilePath}})
		}
	}
	h.call = New(Deps{Config: cfg, Model: dialer, Transport: h.tr, Dispatcher: disp, Sender: h.sender, Summarizer: email.MockSummarizer{Text: "Caller left a message."}}, "call-test")
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() { h.done <- h.call.Run(ctx) }()
	waitFor(t, "model dial", func() bool { return dialer.Count() == 1 })
	h.model = dialer.Session(0)
	waitFor(t, "greeting", func() bool {
		for _, s := range h.model.Sent() {
			if s.Kind == "speak" && strings.Contains(s.Text, "Acme Dental") {
				return true
			}
		}
		return false
	})
	return h
}

func (h *harness) tool(t *testing.T, name, args string) string {
	t.Helper()
	h.n++
	id := "tc" + string(rune('0'+h.n))
	before := len(h.model.Sent())
	h.model.Emit(realtime.Event{Type: realtime.EventToolCall, CallID: id, Name: name, Arguments: args})
	var out string
	waitFor(t, "tool result "+name, func() bool {
		for _, s := range h.model.Sent()[before:] {
			if s.Kind == "tool_result" && s.CallID == id {
				out = s.Text
				return true
			}
		}
		return false
	})
	return out
}

func (h *harness) hangup(t *testing.T) {
	t.Helper()
	h.tr.Disconnect()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not finish")
	}
}

func TestMessageCallConsolidatedEmail(t *testing.T) {
	h := newHarness(t, nil)
	h.model.Emit(realtime.Event{Type: realtime.EventUserTranscript, Text: "I'd like to leave a message"})
	out := h.tool(t, "take_message", `{"caller_name":"Jane","message":"Please call me back","callback_number":"555-0100"}`)
	if !strings.Contains(out, "Message saved") {
		t.Fatalf("take_message: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(h.dir, "messages", "message_*.json"))
	if len(files) != 1 {
		t.Fatalf("expected message file written synchronously, got %d", len(files))
	}
	if a := h.tool(t, "lookup_faq", `{"question":"insurance"}`); !strings.Contains(a, "Delta") {
		t.Errorf("faq: %s", a)
	}
	h.model.Emit(realtime.Event{Type: realtime.EventAgentTranscript, Text: "Your message is saved."})
	h.hangup(t)
	sent := h.sender.Messages()
	if len(sent) != 1 {
		t.Fatalf("expected one consolidated email, got %d", len(sent))
	}
	if !strings.Contains(sent[0].Subject, "Message taken") || !strings.Contains(sent[0].Text, "Please call me back") || !strings.Contains(sent[0].Text, "Summary:") {
		t.Errorf("unexpected email: %s\n%s", sent[0].Subject, sent[0].Text)
	}
	if len(sent[0].Attachments) != 1 || !strings.Contains(string(sent[0].Attachments[0].Content), "**Caller:** I'd like to leave a message") {
		t.Errorf("transcript attachment missing: n=%d ctx=%+v", len(sent[0].Attachments), sent[0].Attachments)
	}
	md := h.call.Metadata()
	if !md.MessageTaken || !md.HasOutcome("message_taken") || len(md.FAQsAnswered) != 1 {
		t.Errorf("metadata wrong: %+v", md)
	}
	mds, _ := filepath.Glob(filepath.Join(h.dir, "transcripts", "*.md"))
	if len(mds) != 1 {
		t.Errorf("markdown transcript not written")
	}
}

func TestTransferAndUnknownDepartment(t *testing.T) {
	h := newHarness(t, nil)
	if out := h.tool(t, "transfer_call", `{"department":"accounts"}`); !strings.Contains(out, "Available departments") {
		t.Errorf("unknown dept: %s", out)
	}
	if out := h.tool(t, "transfer_call", `{"department":"billing"}`); !strings.Contains(out, "Transferring to Billing") {
		t.Errorf("transfer: %s", out)
	}
	if len(h.tr.TransferList()) != 1 || h.tr.TransferList()[0] != "tel:+15551234569" {
		t.Errorf("transfers: %v", h.tr.TransferList())
	}
	h.hangup(t)
	if !h.call.Metadata().HasOutcome("transferred") {
		t.Error("transferred outcome missing")
	}
}

func TestDTMFMenuTransfer(t *testing.T) {
	h := newHarness(t, func(c *config.BusinessConfig) {
		r := "Front Desk"
		c.Dtmf = &config.DtmfConfig{Enabled: true, Digits: map[string]config.DtmfActionConfig{"1": {Action: "transfer", Routing: &r, AcknowledgmentEn: "One moment"}}}
	})
	h.tr.Press("1")
	h.tr.Press("1") // debounced
	waitFor(t, "dtmf transfer", func() bool { return len(h.tr.TransferList()) == 1 })
	time.Sleep(50 * time.Millisecond)
	h.hangup(t)
	if len(h.tr.TransferList()) != 1 {
		t.Errorf("debounce failed: %v", h.tr.TransferList())
	}
	if len(h.call.Metadata().DtmfEvents) != 2 {
		t.Errorf("dtmf events: %+v", h.call.Metadata().DtmfEvents)
	}
}

func TestEndCallAndMaxDuration(t *testing.T) {
	h := newHarness(t, nil)
	if out := h.tool(t, "end_call", `{"reason":"caller_goodbye"}`); !strings.Contains(out, "ending the call") {
		t.Errorf("end_call: %s", out)
	}
	select {
	case <-h.done:
	case <-time.After(6 * time.Second):
		t.Fatal("end_call did not hang up")
	}
	if !h.tr.IsHungUp() || h.call.Metadata().AgentEndReason == nil {
		t.Error("expected hangup with agent end reason")
	}

	h2 := newHarness(t, func(c *config.BusinessConfig) { n := 1; c.Voice.Idle.MaxCallDurationSeconds = &n })
	select {
	case <-h2.done:
	case <-time.After(6 * time.Second):
		t.Fatal("max duration did not end call")
	}
	if r := h2.call.Metadata().AgentEndReason; r == nil || *r != "max_duration_reached" {
		t.Errorf("reason: %v", r)
	}
}

func TestSilenceTimeout(t *testing.T) {
	h := newHarness(t, func(c *config.BusinessConfig) { n := 1; c.Voice.Idle.AbsoluteSilenceSeconds = &n })
	select {
	case <-h.done:
	case <-time.After(6 * time.Second):
		t.Fatal("silence timeout did not end call")
	}
	if r := h.call.Metadata().AgentEndReason; r == nil || *r != "silence_timeout" {
		t.Errorf("reason: %v", r)
	}
}

var _ = os.Getenv
