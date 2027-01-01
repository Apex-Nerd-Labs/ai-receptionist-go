package cascade

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/session"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

func TestSentenceSplitter(t *testing.T) {
	sp := NewSentenceSplitter(50)
	var got []string
	got = append(got, sp.Push("Hello there. How ")...)
	got = append(got, sp.Push("can I help? Great!\nNext")...)
	if rem := sp.Flush(); rem != "" {
		got = append(got, rem)
	}
	want := []string{"Hello there.", "How can I help?", "Great!", "Next"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestOpenAISTTAndTTSFakeServers(t *testing.T) {
	var gotWAVHeader string
	var gotTTSPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			defer f.Close()
			raw, _ := io.ReadAll(f)
			if len(raw) >= 4 {
				gotWAVHeader = string(raw[:4])
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text": "What are your hours?"}`))
		case "/v1/audio/speech":
			_ = json.NewDecoder(r.Body).Decode(&gotTTSPayload)
			w.Header().Set("Content-Type", "application/octet-stream")
			// Emit 4800 bytes of fake PCM16
			_, _ = w.Write(make([]byte, 4800))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stt, err := NewOpenAISTT(SpeechConfig{BaseURL: srv.URL + "/v1", APIKey: "sk-stt-secret"})
	if err != nil {
		t.Fatalf("NewOpenAISTT: %v", err)
	}
	text, err := stt.Transcribe(context.Background(), make([]byte, 960))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "What are your hours?" || gotWAVHeader != "RIFF" {
		t.Errorf("text=%q header=%q", text, gotWAVHeader)
	}

	tts, err := NewOpenAITTS(SpeechConfig{BaseURL: srv.URL + "/v1", Voice: "alloy", APIKey: "sk-tts-secret"})
	if err != nil {
		t.Fatalf("NewOpenAITTS: %v", err)
	}
	var totalBytes int
	err = tts.Synthesize(context.Background(), "We are open 9 to 5.", "", func(pcm []byte) error {
		totalBytes += len(pcm)
		return nil
	})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if totalBytes != 4800 || gotTTSPayload["response_format"] != "pcm" {
		t.Errorf("totalBytes=%d payload=%+v", totalBytes, gotTTSPayload)
	}
}

type fakeSTT struct {
	transcript string
}

func (f *fakeSTT) Transcribe(ctx context.Context, pcm24k []byte) (string, error) {
	return f.transcript, nil
}

type fakeTTS struct {
	mu        sync.Mutex
	sentences []string
	delay     time.Duration
}

func (f *fakeTTS) Synthesize(ctx context.Context, text, voice string, emit func(pcm24k []byte) error) error {
	f.mu.Lock()
	f.sentences = append(f.sentences, text)
	f.mu.Unlock()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return emit([]byte{1, 0, 2, 0})
}

type fakeLLM struct {
	streamFn func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error)
}

func (f *fakeLLM) Name() string { return "fake" }
func (f *fakeLLM) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	return &llm.Response{Content: "ok"}, nil
}
func (f *fakeLLM) Stream(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
	return f.streamFn(ctx, req)
}

func makeLoudFrame() []byte {
	b := make([]byte, 480)
	for i := 0; i < len(b); i += 2 {
		binary.LittleEndian.PutUint16(b[i:i+2], uint16(8000))
	}
	return b
}

func makeQuietFrame() []byte {
	return make([]byte, 480)
}

func TestCascadeSessionStreamAndBargeIn(t *testing.T) {
	var canceled atomic.Bool
	tts := &fakeTTS{}
	prov := &fakeLLM{
		streamFn: func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
			ch := make(chan llm.StreamEvent, 8)
			go func() {
				defer close(ch)
				ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "Hello caller. "}
				select {
				case <-time.After(15 * time.Millisecond):
					ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "How can I help?"}
					ch <- llm.StreamEvent{Type: llm.EventDone}
				case <-ctx.Done():
					canceled.Store(true)
				}
			}()
			return ch, nil
		},
	}

	d := NewDialer(prov, &fakeSTT{transcript: "Hi there"}, tts)
	d.SilenceFrames = 2
	sess, err := d.Dial(context.Background(), realtime.SessionConfig{Instructions: "Be nice", Voice: "alloy"})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer sess.Close()

	// Send speech frames then silence frames to trigger VAD -> STT -> LLM -> TTS.
	_ = sess.SendAudio(context.Background(), makeLoudFrame())
	_ = sess.SendAudio(context.Background(), makeQuietFrame())
	_ = sess.SendAudio(context.Background(), makeQuietFrame())

	var sawUser, sawAudio, sawAgent, sawDone bool
	deadline := time.After(2 * time.Second)
	for !sawDone {
		select {
		case ev := <-sess.Events():
			switch ev.Type {
			case realtime.EventUserTranscript:
				sawUser = ev.Text == "Hi there"
			case realtime.EventAudio:
				sawAudio = true
			case realtime.EventAgentTranscript:
				sawAgent = strings.Contains(ev.Text, "Hello caller.")
			case realtime.EventResponseDone:
				sawDone = true
			case realtime.EventError:
				t.Fatalf("unexpected error: %v", ev.Err)
			}
		case <-deadline:
			t.Fatal("timed out waiting for cascaded response")
		}
	}
	if !sawUser || !sawAudio || !sawAgent {
		t.Errorf("flags user=%v audio=%v agent=%v", sawUser, sawAudio, sawAgent)
	}
	tts.mu.Lock()
	if len(tts.sentences) != 2 {
		t.Errorf("expected 2 streamed sentences to TTS, got %v", tts.sentences)
	}
	tts.mu.Unlock()

	// Barge-in test: slow LLM stream gets cancelled as soon as caller speaks.
	slowProv := &fakeLLM{
		streamFn: func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
			ch := make(chan llm.StreamEvent, 2)
			go func() {
				defer close(ch)
				ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "Starting long reply. "}
				<-ctx.Done()
				canceled.Store(true)
			}()
			return ch, nil
		},
	}
	d2 := NewDialer(slowProv, &fakeSTT{transcript: "Tell me more"}, &fakeTTS{})
	d2.SilenceFrames = 2
	sess2, _ := d2.Dial(context.Background(), realtime.SessionConfig{})
	defer sess2.Close()

	_ = sess2.SendAudio(context.Background(), makeLoudFrame())
	_ = sess2.SendAudio(context.Background(), makeQuietFrame())
	_ = sess2.SendAudio(context.Background(), makeQuietFrame())

	// Wait for first audio chunk then barge in with loud audio.
	gotFirstAudio := false
	for !gotFirstAudio {
		select {
		case ev := <-sess2.Events():
			if ev.Type == realtime.EventAudio {
				gotFirstAudio = true
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first audio before barge-in")
		}
	}
	_ = sess2.SendAudio(context.Background(), makeLoudFrame())

	// Expect cancellation to propagate promptly.
	waitDeadline := time.Now().Add(1 * time.Second)
	for !canceled.Load() && time.Now().Before(waitDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatal("expected barge-in to cancel active LLM stream context")
	}
}

func TestCascadeWiredIntoSessionWithToolCall(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	var turn atomic.Int32
	var sawToolResult atomic.Bool
	prov := &fakeLLM{
		streamFn: func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
			n := turn.Add(1)
			ch := make(chan llm.StreamEvent, 4)
			go func() {
				defer close(ch)
				if n == 1 {
					ch <- llm.StreamEvent{
						Type: llm.EventToolCallDone,
						ToolCall: &llm.ToolCall{
							ID:        "tc_hours_1",
							Name:      "get_business_hours",
							Arguments: "{}",
						},
					}
					ch <- llm.StreamEvent{Type: llm.EventDone}
					return
				}
				for _, m := range req.Messages {
					if m.Role == llm.RoleTool && m.ToolCallID == "tc_hours_1" && m.Content != "" {
						sawToolResult.Store(true)
					}
				}
				ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "We are open Monday through Friday."}
				ch <- llm.StreamEvent{Type: llm.EventDone}
			}()
			return ch, nil
		},
	}

	d := NewDialer(prov, &fakeSTT{transcript: "What are your hours?"}, &fakeTTS{})
	d.SilenceFrames = 2
	tr := telephony.NewMockTransport("+15550001111")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	call := session.New(session.Deps{
		Config:    cfg,
		Transport: tr,
		Model:     d,
		ModelName: "fake-cascade",
	}, "call-cascade-1")

	done := make(chan error, 1)
	go func() { done <- call.Run(ctx) }()

	// Give greeting a brief moment, then feed caller utterance.
	time.Sleep(40 * time.Millisecond)
	tr.PushAudio(makeLoudFrame())
	tr.PushAudio(makeQuietFrame())
	tr.PushAudio(makeQuietFrame())

	deadline := time.Now().Add(3 * time.Second)
	for !sawToolResult.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	tr.Disconnect()
	<-done

	if !sawToolResult.Load() {
		t.Fatal("expected session.Call to execute get_business_hours and return tool result to cascaded LLM")
	}
	if tr.PlayedBytes() == 0 {
		t.Fatal("expected synthesized audio to be played to caller transport")
	}
}
