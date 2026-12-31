package session

import (
	"errors"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
)

func countSent(m *realtime.MockSession, kind string) int {
	n := 0
	for _, s := range m.Sent() {
		if s.Kind == kind {
			n++
		}
	}
	return n
}

func TestRecoverableRealtimeErrorRetries(t *testing.T) {
	h := newHarness(t, nil)
	before := countSent(h.model, "create_response")
	h.model.Emit(realtime.Event{Type: realtime.EventError, Err: errors.New("server_error response failed")})
	h.model.Emit(realtime.Event{Type: realtime.EventError, Err: errors.New("rate_limit")}) // burst collapsed
	waitFor(t, "recovery", func() bool { return countSent(h.model, "create_response") > before })
	time.Sleep(1200 * time.Millisecond)
	if got := countSent(h.model, "create_response") - before; got != 1 {
		t.Errorf("recoveries = %d, want 1", got)
	}
	h.hangup(t)
}

func TestNonRecoverableErrorIgnored(t *testing.T) {
	h := newHarness(t, nil)
	before := countSent(h.model, "create_response")
	h.model.Emit(realtime.Event{Type: realtime.EventError, Err: errors.New("invalid_request_error")})
	time.Sleep(1200 * time.Millisecond)
	if got := countSent(h.model, "create_response") - before; got != 0 {
		t.Errorf("unexpected recovery: %d", got)
	}
	h.hangup(t)
}

func TestModelCloseEndsCall(t *testing.T) {
	h := newHarness(t, nil)
	h.model.Emit(realtime.Event{Type: realtime.EventClosed, Err: errors.New("closed")})
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not end after model closed")
	}
	if !h.tr.IsHungUp() {
		t.Error("expected hangup")
	}
}
