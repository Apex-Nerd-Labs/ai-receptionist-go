// Package realtime defines the speech-to-speech model interface and an
// OpenAI Realtime API websocket client.
package realtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// Tool describes a function tool exposed to the model.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// SessionConfig configures a model session.
type SessionConfig struct {
	Instructions            string
	Voice                   string
	Model                   string
	Tools                   []Tool
	ReasoningEffort         string
	MaxResponseOutputTokens int
	TranscribeInput         bool
}

// EventType classifies model events.
type EventType string

const (
	EventAudio           EventType = "audio"            // model audio chunk (PCM16 24kHz mono)
	EventAudioDone       EventType = "audio_done"       // model finished emitting audio for a response
	EventAgentTranscript EventType = "agent_transcript" // final transcript of agent speech
	EventUserTranscript  EventType = "user_transcript"  // final transcript of caller speech
	EventSpeechStarted   EventType = "speech_started"   // caller started speaking (barge-in)
	EventSpeechStopped   EventType = "speech_stopped"
	EventToolCall        EventType = "tool_call"
	EventResponseDone    EventType = "response_done"
	EventError           EventType = "error"
	EventClosed          EventType = "closed"
)

// Event is emitted by a session.
type Event struct {
	Type      EventType
	Audio     []byte
	Text      string
	CallID    string
	Name      string
	Arguments string
	Err       error
	ToolCalls int    // for response_done: number of tool calls in the response
	ItemID    string // for audio events: the assistant message item the audio belongs to
}

// Session is a live model session.
type Session interface {
	SendAudio(ctx context.Context, pcm []byte) error
	SendToolResult(ctx context.Context, callID, output string) error
	// Speak makes the model say the given text (verbatim instruction).
	Speak(ctx context.Context, text string) error
	// CreateResponse asks the model to respond.
	CreateResponse(ctx context.Context) error
	// CancelResponse cancels the in-flight response.
	CancelResponse(ctx context.Context) error
	// Truncate cuts unplayed audio of an assistant item (barge-in), so the
	// model's context only contains what the caller actually heard.
	Truncate(ctx context.Context, itemID string, audioEndMs int) error
	Events() <-chan Event
	Close() error
}

// Dialer opens sessions.
type Dialer interface {
	Dial(ctx context.Context, cfg SessionConfig) (Session, error)
}

// ---- OpenAI ----

// OpenAIDialer connects to the OpenAI Realtime API.
type OpenAIDialer struct {
	APIKey  string
	BaseURL string // default wss://api.openai.com/v1/realtime
}

type oaSession struct {
	conn   *websocket.Conn
	events chan Event
	cancel context.CancelFunc
	wmu    sync.Mutex
	once   sync.Once
}

func toolDefs(tools []Tool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		params := t.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{"type": "function", "name": t.Name, "description": t.Description, "parameters": params})
	}
	return out
}

// SessionUpdate builds the GA session.update payload.
func SessionUpdate(cfg SessionConfig) map[string]any {
	session := map[string]any{
		"type":         "realtime",
		"instructions": cfg.Instructions,
		"audio": map[string]any{
			"input": map[string]any{
				"format":         map[string]any{"type": "audio/pcm", "rate": 24000},
				"turn_detection": map[string]any{"type": "server_vad"},
				"transcription":  map[string]any{"model": "gpt-live-transcribe"},
			},
			"output": map[string]any{
				"format": map[string]any{"type": "audio/pcm", "rate": 24000},
				"voice":  cfg.Voice,
			},
		},
		"tools":       toolDefs(cfg.Tools),
		"tool_choice": "auto",
	}
	if cfg.ReasoningEffort != "" {
		session["reasoning"] = map[string]any{"effort": cfg.ReasoningEffort}
	}
	if cfg.MaxResponseOutputTokens > 0 {
		session["max_output_tokens"] = cfg.MaxResponseOutputTokens
	}
	return map[string]any{"type": "session.update", "session": session}
}

// Dial opens a realtime session.
func (d *OpenAIDialer) Dial(ctx context.Context, cfg SessionConfig) (Session, error) {
	base := d.BaseURL
	if base == "" {
		base = "wss://api.openai.com/v1/realtime"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("model", cfg.Model)
	u.RawQuery = q.Encode()
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + d.APIKey}},
	})
	if err != nil {
		return nil, fmt.Errorf("realtime connect: %w", err)
	}
	conn.SetReadLimit(16 << 20)
	rctx, cancel := context.WithCancel(context.Background())
	s := &oaSession{conn: conn, events: make(chan Event, 256), cancel: cancel}
	if err := s.send(ctx, SessionUpdate(cfg)); err != nil {
		cancel()
		conn.Close(websocket.StatusInternalError, "")
		return nil, err
	}
	go s.readLoop(rctx)
	return s, nil
}

func (s *oaSession) send(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.conn.Write(ctx, websocket.MessageText, b)
}

func (s *oaSession) emit(ctx context.Context, e Event) {
	select {
	case s.events <- e:
	case <-ctx.Done():
	}
}

func (s *oaSession) readLoop(ctx context.Context) {
	defer close(s.events)
	for {
		_, data, err := s.conn.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.emit(context.Background(), Event{Type: EventClosed, Err: err})
			}
			return
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		str := func(k string) string { v, _ := m[k].(string); return v }
		switch str("type") {
		case "response.output_audio.delta", "response.audio.delta":
			pcm, _ := base64.StdEncoding.DecodeString(str("delta"))
			s.emit(ctx, Event{Type: EventAudio, Audio: pcm, ItemID: str("item_id")})
		case "response.output_audio.done", "response.audio.done":
			s.emit(ctx, Event{Type: EventAudioDone})
		case "response.output_audio_transcript.done", "response.audio_transcript.done":
			s.emit(ctx, Event{Type: EventAgentTranscript, Text: str("transcript")})
		case "conversation.item.input_audio_transcription.completed":
			s.emit(ctx, Event{Type: EventUserTranscript, Text: str("transcript")})
		case "input_audio_buffer.speech_started":
			s.emit(ctx, Event{Type: EventSpeechStarted})
		case "input_audio_buffer.speech_stopped":
			s.emit(ctx, Event{Type: EventSpeechStopped})
		case "response.function_call_arguments.done":
			s.emit(ctx, Event{Type: EventToolCall, CallID: str("call_id"), Name: str("name"), Arguments: str("arguments")})
		case "response.done":
			n := 0
			if r, ok := m["response"].(map[string]any); ok {
				if out, ok := r["output"].([]any); ok {
					for _, o := range out {
						if om, ok := o.(map[string]any); ok && om["type"] == "function_call" {
							n++
						}
					}
				}
			}
			s.emit(ctx, Event{Type: EventResponseDone, ToolCalls: n})
		case "error":
			msg := "realtime error"
			if e, ok := m["error"].(map[string]any); ok {
				code, _ := e["code"].(string)
				typ, _ := e["type"].(string)
				text, _ := e["message"].(string)
				msg = strings.TrimSpace(strings.Join([]string{typ, code, text}, " "))
			}
			s.emit(ctx, Event{Type: EventError, Err: fmt.Errorf("%s", msg)})
		}
	}
}

func (s *oaSession) SendAudio(ctx context.Context, pcm []byte) error {
	return s.send(ctx, map[string]any{"type": "input_audio_buffer.append", "audio": base64.StdEncoding.EncodeToString(pcm)})
}

func (s *oaSession) SendToolResult(ctx context.Context, callID, output string) error {
	if err := s.send(ctx, map[string]any{"type": "conversation.item.create", "item": map[string]any{
		"type": "function_call_output", "call_id": callID, "output": output,
	}}); err != nil {
		return err
	}
	return s.CreateResponse(ctx)
}

func (s *oaSession) Speak(ctx context.Context, text string) error {
	return s.send(ctx, map[string]any{"type": "response.create", "response": map[string]any{
		"instructions": "Say exactly the following, and nothing else: " + text,
	}})
}

func (s *oaSession) CreateResponse(ctx context.Context) error {
	return s.send(ctx, map[string]any{"type": "response.create"})
}

func (s *oaSession) CancelResponse(ctx context.Context) error {
	return s.send(ctx, map[string]any{"type": "response.cancel"})
}

// Truncate implements Session.
func (s *oaSession) Truncate(ctx context.Context, itemID string, audioEndMs int) error {
	if itemID == "" {
		return nil
	}
	if audioEndMs < 0 {
		audioEndMs = 0
	}
	return s.send(ctx, map[string]any{"type": "conversation.item.truncate", "item_id": itemID, "content_index": 0, "audio_end_ms": audioEndMs})
}

func (s *oaSession) Events() <-chan Event { return s.events }

func (s *oaSession) Close() error {
	var err error
	s.once.Do(func() {
		s.cancel()
		err = s.conn.Close(websocket.StatusNormalClosure, "")
	})
	return err
}
