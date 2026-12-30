package realtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func next(t *testing.T, s Session) Event {
	t.Helper()
	select {
	case e, ok := <-s.Events():
		if !ok {
			t.Fatal("events closed")
		}
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for event")
	}
	return Event{}
}

func TestOpenAIRealtimeClient(t *testing.T) {
	got := make(chan map[string]any, 16)
	var auth, model string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		model = r.URL.Query().Get("model")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		send := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			got <- m
			switch m["type"] {
			case "session.update":
				send(map[string]any{"type": "input_audio_buffer.speech_started"})
				send(map[string]any{"type": "conversation.item.input_audio_transcription.completed", "transcript": "hello"})
				send(map[string]any{"type": "response.output_audio.delta", "item_id": "item_9", "delta": base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})})
				send(map[string]any{"type": "response.output_audio_transcript.done", "transcript": "Hi there"})
				send(map[string]any{"type": "response.function_call_arguments.done", "call_id": "c1", "name": "lookup_faq", "arguments": "{}"})
			}
		}
	}))
	defer srv.Close()

	d := &OpenAIDialer{APIKey: "test-key", BaseURL: "ws" + strings.TrimPrefix(srv.URL, "http")}
	ctx := context.Background()
	s, err := d.Dial(ctx, SessionConfig{Model: "gpt-realtime", Voice: "marin", Instructions: "be nice", TranscribeInput: true,
		Tools: []Tool{{Name: "lookup_faq", Description: "faq", Parameters: map[string]any{"type": "object"}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	upd := <-got
	if upd["type"] != "session.update" {
		t.Fatalf("first message: %v", upd)
	}
	if auth != "Bearer test-key" || model != "gpt-realtime" {
		t.Errorf("auth=%q model=%q", auth, model)
	}
	if !strings.Contains(string(mustJSON(upd)), "lookup_faq") {
		t.Errorf("tools missing from session.update: %v", upd)
	}

	want := []EventType{EventSpeechStarted, EventUserTranscript, EventAudio, EventAgentTranscript, EventToolCall}
	for _, w := range want {
		e := next(t, s)
		if e.Type != w {
			t.Fatalf("got %s want %s", e.Type, w)
		}
		switch w {
		case EventUserTranscript:
			if e.Text != "hello" {
				t.Errorf("user transcript %q", e.Text)
			}
		case EventAudio:
			if len(e.Audio) != 4 {
				t.Errorf("audio len %d", len(e.Audio))
			}
			if e.ItemID != "item_9" {
				t.Errorf("audio item id %q", e.ItemID)
			}
		case EventToolCall:
			if e.CallID != "c1" || e.Name != "lookup_faq" {
				t.Errorf("tool call %+v", e)
			}
		}
	}

	if err := s.SendAudio(ctx, []byte{9, 9}); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["type"] != "input_audio_buffer.append" {
		t.Errorf("send audio: %v", m)
	}
	if err := s.SendToolResult(ctx, "c1", "answer"); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["type"] != "conversation.item.create" {
		t.Errorf("tool result: %v", m)
	}
	if m := <-got; m["type"] != "response.create" {
		t.Errorf("expected response.create after tool result, got %v", m)
	}
	if err := s.Speak(ctx, "Welcome"); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["type"] != "response.create" || !strings.Contains(string(mustJSON(m)), "Welcome") {
		t.Errorf("speak: %v", m)
	}
	if err := s.Truncate(ctx, "item_9", 640); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["type"] != "conversation.item.truncate" || m["item_id"] != "item_9" || m["audio_end_ms"] != float64(640) || m["content_index"] != float64(0) {
		t.Errorf("truncate: %v", m)
	}
	if err := s.CancelResponse(ctx); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["type"] != "response.cancel" {
		t.Errorf("cancel: %v", m)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestMockSession(t *testing.T) {
	d := &MockDialer{}
	s, err := d.Dial(context.Background(), SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	m := d.Session(0)
	m.Emit(Event{Type: EventUserTranscript, Text: "hi"})
	if e := next(t, s); e.Text != "hi" {
		t.Errorf("got %+v", e)
	}
	_ = s.SendToolResult(context.Background(), "x", "out")
	if sent := m.Sent(); len(sent) != 1 || sent[0].Kind != "tool_result" {
		t.Errorf("sent %+v", sent)
	}
}
