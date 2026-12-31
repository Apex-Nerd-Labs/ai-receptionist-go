package session

import (
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
)

func TestBargeInTruncatesUnplayedAudio(t *testing.T) {
	h := newHarness(t, nil)
	// 2 seconds of agent audio, interrupted almost immediately.
	audio := make([]byte, 24000*2*2)
	h.model.Emit(realtime.Event{Type: realtime.EventAudio, Audio: audio, ItemID: "item_1"})
	waitFor(t, "audio queued", func() bool { return h.tr.QueuedDuration() > 1500*time.Millisecond })
	time.Sleep(200 * time.Millisecond)
	h.model.Emit(realtime.Event{Type: realtime.EventSpeechStarted})
	var tr *realtime.Sent
	waitFor(t, "truncate", func() bool {
		for _, s := range h.model.Sent() {
			if s.Kind == "truncate" {
				s := s
				tr = &s
				return true
			}
		}
		return false
	})
	if tr.CallID != "item_1" || tr.AudioMs < 100 || tr.AudioMs > 1200 {
		t.Errorf("truncate %+v", *tr)
	}
	if h.tr.QueuedDuration() != 0 {
		t.Errorf("playback not cleared: %v", h.tr.QueuedDuration())
	}
	h.hangup(t)
}

func TestNoTruncateWhenFullyPlayed(t *testing.T) {
	h := newHarness(t, nil)
	h.model.Emit(realtime.Event{Type: realtime.EventAudio, Audio: make([]byte, 4800), ItemID: "item_2"}) // 100 ms
	time.Sleep(400 * time.Millisecond)
	h.model.Emit(realtime.Event{Type: realtime.EventSpeechStarted})
	time.Sleep(200 * time.Millisecond)
	for _, s := range h.model.Sent() {
		if s.Kind == "truncate" {
			t.Errorf("unexpected truncate %+v", s)
		}
	}
	h.hangup(t)
}
