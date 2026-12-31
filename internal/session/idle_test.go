package session

import (
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
)

func shortAway(c *config.BusinessConfig) {
	c.Voice.Idle.AwaySeconds = 0.3
	c.Voice.Idle.SilenceGraceSeconds = 0.3
}

func TestAwaySilenceHangsUp(t *testing.T) {
	h := newHarness(t, shortAway)
	select {
	case <-h.done:
	case <-time.After(6 * time.Second):
		t.Fatal("away silence did not end call")
	}
	if r := h.call.Metadata().AgentEndReason; r == nil || *r != "silence_timeout" {
		t.Errorf("reason: %v", r)
	}
	if !h.tr.IsHungUp() {
		t.Error("expected hangup")
	}
}

func TestCallerActivityResetsAway(t *testing.T) {
	h := newHarness(t, shortAway)
	for i := 0; i < 6; i++ {
		time.Sleep(200 * time.Millisecond)
		h.model.Emit(realtime.Event{Type: realtime.EventSpeechStarted})
	}
	select {
	case <-h.done:
		t.Fatal("call ended while caller kept speaking")
	default:
	}
	h.hangup(t)
}

func TestSilenceHangupDisabled(t *testing.T) {
	h := newHarness(t, func(c *config.BusinessConfig) {
		shortAway(c)
		off := false
		c.Voice.Idle.SilenceHangupEnabled = &off
	})
	time.Sleep(1500 * time.Millisecond)
	select {
	case <-h.done:
		t.Fatal("call ended although silence hangup is disabled")
	default:
	}
	h.hangup(t)
}
