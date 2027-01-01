package cascade

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
)

func TestDeepgramStreamingEndpointingAndBargeIn(t *testing.T) {
	secret := "dg-secret-token-123456"
	var gotAuth, gotQuery string
	var mu sync.Mutex
	var gotBinaryBytes int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		mu.Unlock()

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		ctx := r.Context()
		mt, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if mt == websocket.MessageBinary {
			mu.Lock()
			gotBinaryBytes += len(data)
			mu.Unlock()
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"SpeechStarted"}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Results","is_final":false,"speech_final":false,"channel":{"alternatives":[{"transcript":"what are"}]}}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Results","is_final":true,"speech_final":true,"channel":{"alternatives":[{"transcript":"What are your hours?"}]}}`))

		mt, data, err = conn.Read(ctx)
		if err != nil {
			return
		}
		if mt == websocket.MessageBinary {
			mu.Lock()
			gotBinaryBytes += len(data)
			mu.Unlock()
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Results","is_final":true,"speech_final":false,"channel":{"alternatives":[{"transcript":"Thank you"}]}}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"UtteranceEnd"}`))

		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	dg, err := NewDeepgramSTT(DeepgramConfig{
		BaseURL:        srv.URL,
		Model:          "nova-3",
		Language:       "en",
		SampleRate:     24000,
		EndpointingMs:  300,
		UtteranceEndMs: 1000,
		APIKey:         secret,
	})
	if err != nil {
		t.Fatalf("NewDeepgramSTT: %v", err)
	}

	var llmTurn atomic.Int32
	prov := &fakeLLM{
		streamFn: func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
			n := llmTurn.Add(1)
			ch := make(chan llm.StreamEvent, 4)
			go func() {
				defer close(ch)
				if n == 1 {
					ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "We are open 8 to 5."}
				} else {
					ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "You are welcome."}
				}
				ch <- llm.StreamEvent{Type: llm.EventDone}
			}()
			return ch, nil
		},
	}

	d := NewDialer(prov, dg, &fakeTTS{})
	sess, err := d.Dial(context.Background(), realtime.SessionConfig{Instructions: "Be concise", Voice: "alloy"})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer sess.Close()

	if err := sess.SendAudio(context.Background(), makeQuietFrame()); err != nil {
		t.Fatalf("SendAudio 1: %v", err)
	}

	var transcripts []string
	var sawSpeechStarted bool
	deadline := time.After(3 * time.Second)
	for len(transcripts) < 1 {
		select {
		case ev := <-sess.Events():
			switch ev.Type {
			case realtime.EventSpeechStarted:
				sawSpeechStarted = true
			case realtime.EventUserTranscript:
				transcripts = append(transcripts, ev.Text)
			case realtime.EventError:
				t.Fatalf("unexpected error: %v", ev.Err)
			}
		case <-deadline:
			t.Fatal("timed out waiting for first Deepgram transcript")
		}
	}

	if err := sess.SendAudio(context.Background(), makeQuietFrame()); err != nil {
		t.Fatalf("SendAudio 2: %v", err)
	}
	for len(transcripts) < 2 {
		select {
		case ev := <-sess.Events():
			if ev.Type == realtime.EventUserTranscript {
				transcripts = append(transcripts, ev.Text)
			}
		case <-deadline:
			t.Fatal("timed out waiting for UtteranceEnd transcript")
		}
	}

	if !sawSpeechStarted {
		t.Error("expected EventSpeechStarted from Deepgram SpeechStarted")
	}
	if transcripts[0] != "What are your hours?" || transcripts[1] != "Thank you" {
		t.Errorf("transcripts = %q", transcripts)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotAuth != "Token "+secret {
		t.Errorf("Authorization = %q, want Token ...", gotAuth)
	}
	for _, want := range []string{"model=nova-3", "encoding=linear16", "sample_rate=24000", "interim_results=true", "vad_events=true", "endpointing=300", "utterance_end_ms=1000", "language=en"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query %q missing %q", gotQuery, want)
		}
	}
	if gotBinaryBytes == 0 {
		t.Error("expected binary PCM audio frames sent to Deepgram")
	}
}

func TestDeepgramTranscribeAndErrorRedaction(t *testing.T) {
	secret := "dg-secret-never-leak-999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx := r.Context()
		for {
			mt, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if mt == websocket.MessageText && strings.Contains(string(data), "Finalize") {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Results","is_final":true,"speech_final":true,"channel":{"alternatives":[{"transcript":"hello from wav"}]}}`))
				return
			}
		}
	}))
	defer srv.Close()

	dg, _ := NewDeepgramSTT(DeepgramConfig{BaseURL: srv.URL, APIKey: secret})
	got, err := dg.Transcribe(context.Background(), make([]byte, 9600))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if got != "hello from wav" {
		t.Errorf("got %q, want %q", got, "hello from wav")
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"Error","description":"bad token `+secret+`"}`))
	}))
	defer errSrv.Close()

	dgErr, _ := NewDeepgramSTT(DeepgramConfig{BaseURL: errSrv.URL, APIKey: secret})
	_, err = dgErr.Transcribe(context.Background(), make([]byte, 960))
	if err == nil {
		t.Fatal("expected error from Deepgram Error event")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("Deepgram secret leaked in error: %s", err.Error())
	}
}

type failingStreamSTT struct{}

func (failingStreamSTT) OpenStream(ctx context.Context) (StreamingSTTSession, error) {
	return nil, errors.New("stream unavailable")
}

func TestCascadeFallsBackToEnergyVADWhenStreamingUnavailable(t *testing.T) {
	prov := &fakeLLM{
		streamFn: func(ctx context.Context, req llm.Request) (<-chan llm.StreamEvent, error) {
			ch := make(chan llm.StreamEvent, 2)
			ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "Fallback reply."}
			ch <- llm.StreamEvent{Type: llm.EventDone}
			close(ch)
			return ch, nil
		},
	}
	d := NewDialer(prov, &fakeSTT{transcript: "Fallback works"}, &fakeTTS{})
	d.StreamingSTT = failingStreamSTT{}
	d.SilenceFrames = 2

	sess, err := d.Dial(context.Background(), realtime.SessionConfig{})
	if err != nil {
		t.Fatalf("Dial should fall back to energy VAD, got err: %v", err)
	}
	defer sess.Close()

	_ = sess.SendAudio(context.Background(), makeLoudFrame())
	_ = sess.SendAudio(context.Background(), makeQuietFrame())
	_ = sess.SendAudio(context.Background(), makeQuietFrame())

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sess.Events():
			if ev.Type == realtime.EventUserTranscript && ev.Text == "Fallback works" {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for energy VAD fallback transcript")
		}
	}
}

func TestElevenLabsStreamingBargeInAndRedaction(t *testing.T) {
	secret := "el-secret-key-xyz987654"
	var gotKey, gotPath, gotQuery string
	var gotMsgs []string
	var mu sync.Mutex

	chunk1 := make([]byte, 960)
	chunk2 := make([]byte, 960)
	chunk1[0], chunk1[1] = 10, 0
	chunk2[0], chunk2[1] = 20, 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotKey = r.Header.Get("xi-api-key")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		mu.Unlock()

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx := r.Context()

		for i := 0; i < 3; i++ {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			gotMsgs = append(gotMsgs, string(data))
			mu.Unlock()
		}

		if r.URL.Query().Get("model_id") == "err-model" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"error":"unauthorized","message":"bad key `+secret+`"}`))
			return
		}

		msg1, _ := json.Marshal(map[string]any{"audio": base64.StdEncoding.EncodeToString(chunk1), "isFinal": false})
		_ = conn.Write(ctx, websocket.MessageText, msg1)

		if r.URL.Query().Get("model_id") == "slow-model" {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return
			}
		}

		msg2, _ := json.Marshal(map[string]any{"audio": base64.StdEncoding.EncodeToString(chunk2), "isFinal": true})
		_ = conn.Write(ctx, websocket.MessageText, msg2)
	}))
	defer srv.Close()

	el, err := NewElevenLabsTTS(ElevenLabsConfig{
		BaseURL:    srv.URL,
		Model:      "eleven_flash_v2_5",
		VoiceID:    "voice_123",
		SampleRate: 24000,
		APIKey:     secret,
	})
	if err != nil {
		t.Fatalf("NewElevenLabsTTS: %v", err)
	}
	var totalBytes int
	err = el.Synthesize(context.Background(), "Hello caller.", "", func(pcm []byte) error {
		totalBytes += len(pcm)
		return nil
	})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if totalBytes != 1920 {
		t.Errorf("totalBytes = %d, want 1920", totalBytes)
	}
	mu.Lock()
	if gotKey != secret || !strings.Contains(gotPath, "/v1/text-to-speech/voice_123/stream-input") || !strings.Contains(gotQuery, "output_format=pcm_24000") || len(gotMsgs) != 3 {
		t.Errorf("key=%q path=%q query=%q msgs=%d", gotKey, gotPath, gotQuery, len(gotMsgs))
	}
	mu.Unlock()

	elSlow, _ := NewElevenLabsTTS(ElevenLabsConfig{BaseURL: srv.URL, Model: "slow-model", VoiceID: "voice_123", APIKey: secret})
	ctx, cancel := context.WithCancel(context.Background())
	var chunks int
	err = elSlow.Synthesize(ctx, "Long message.", "", func(pcm []byte) error {
		chunks++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled on barge-in, got %v", err)
	}
	if chunks != 1 {
		t.Errorf("expected 1 chunk before barge-in cancel, got %d", chunks)
	}

	elErr, _ := NewElevenLabsTTS(ElevenLabsConfig{BaseURL: srv.URL, Model: "err-model", VoiceID: "voice_123", APIKey: secret})
	err = elErr.Synthesize(context.Background(), "Hi", "", func(pcm []byte) error { return nil })
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("expected redacted error, got %v", err)
	}
}

func TestCartesiaStreamingBargeInCancelAndRedaction(t *testing.T) {
	secret := "ct-secret-key-abc12345"
	var gotKey, gotVersion, gotPath string
	var gotReq map[string]any
	var sawCancel atomic.Bool
	var mu sync.Mutex

	chunk := make([]byte, 960)
	chunk[0] = 42

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotKey = r.Header.Get("X-API-Key")
		gotVersion = r.Header.Get("Cartesia-Version")
		gotPath = r.URL.Path
		mu.Unlock()

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx := r.Context()

		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req map[string]any
		_ = json.Unmarshal(data, &req)
		mu.Lock()
		gotReq = req
		mu.Unlock()

		if req["model_id"] == "err-model" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"error","status_code":401,"error":"invalid key `+secret+`"}`))
			return
		}

		ctxID, _ := req["context_id"].(string)
		m1, _ := json.Marshal(map[string]any{
			"type":       "chunk",
			"data":       base64.StdEncoding.EncodeToString(chunk),
			"done":       false,
			"context_id": ctxID,
		})
		_ = conn.Write(ctx, websocket.MessageText, m1)

		if req["model_id"] == "slow-model" {
			rctx, rcancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer rcancel()
			if _, cdata, err := conn.Read(rctx); err == nil {
				var cmsg map[string]any
				if json.Unmarshal(cdata, &cmsg) == nil && cmsg["cancel"] == true && cmsg["context_id"] == ctxID {
					sawCancel.Store(true)
				}
			}
			return
		}

		m2, _ := json.Marshal(map[string]any{"type": "done", "done": true, "context_id": ctxID})
		_ = conn.Write(ctx, websocket.MessageText, m2)
	}))
	defer srv.Close()

	ct, err := NewCartesiaTTS(CartesiaConfig{
		BaseURL:    srv.URL,
		Model:      "sonic-3.6",
		VoiceID:    "voice-uuid-1",
		Language:   "en",
		SampleRate: 24000,
		APIVersion: "2026-08-14",
		APIKey:     secret,
	})
	if err != nil {
		t.Fatalf("NewCartesiaTTS: %v", err)
	}
	var gotBytes int
	err = ct.Synthesize(context.Background(), "Hello from Cartesia.", "", func(pcm []byte) error {
		gotBytes += len(pcm)
		return nil
	})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if gotBytes != 960 {
		t.Errorf("gotBytes = %d, want 960", gotBytes)
	}
	mu.Lock()
	if gotKey != secret || gotVersion != "2026-08-14" || gotPath != "/tts/websocket" {
		t.Errorf("key=%q version=%q path=%q", gotKey, gotVersion, gotPath)
	}
	if gotReq["model_id"] != "sonic-3.6" {
		t.Errorf("model_id = %v", gotReq["model_id"])
	}
	mu.Unlock()

	ctSlow, _ := NewCartesiaTTS(CartesiaConfig{BaseURL: srv.URL, Model: "slow-model", VoiceID: "voice-uuid-1", APIKey: secret})
	ctx, cancel := context.WithCancel(context.Background())
	var chunks int
	err = ctSlow.Synthesize(ctx, "Interrupt me.", "", func(pcm []byte) error {
		chunks++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
	if chunks != 1 {
		t.Errorf("expected 1 chunk before cancel, got %d", chunks)
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for !sawCancel.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !sawCancel.Load() {
		t.Error("expected Cartesia server to receive cancel frame on barge-in")
	}

	ctErr, _ := NewCartesiaTTS(CartesiaConfig{BaseURL: srv.URL, Model: "err-model", VoiceID: "voice-uuid-1", APIKey: secret})
	err = ctErr.Synthesize(context.Background(), "Hi", "", func(pcm []byte) error { return nil })
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("expected redacted error, got %v", err)
	}
}

func TestWAVDecodeAndResamplePCM16(t *testing.T) {
	const (
		rate     = 16000
		channels = 2
		frames   = 1600
	)
	pcm := make([]byte, frames*channels*2)
	for i := 0; i < frames; i++ {
		binary.LittleEndian.PutUint16(pcm[i*4:i*4+2], uint16(1000))
		binary.LittleEndian.PutUint16(pcm[i*4+2:i*4+4], uint16(3000))
	}
	wav := make([]byte, 44+len(pcm))
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+len(pcm)))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], channels)
	binary.LittleEndian.PutUint32(wav[24:28], rate)
	binary.LittleEndian.PutUint32(wav[28:32], rate*channels*2)
	binary.LittleEndian.PutUint16(wav[32:34], channels*2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(len(pcm)))
	copy(wav[44:], pcm)

	out, err := ReadWAVToPCM24k(wav)
	if err != nil {
		t.Fatalf("ReadWAVToPCM24k: %v", err)
	}
	if len(out) != 4800 {
		t.Fatalf("len(out) = %d, want 4800", len(out))
	}
	mid := int16(binary.LittleEndian.Uint16(out[2000:2002]))
	if mid < 1990 || mid > 2010 {
		t.Errorf("downmixed+resampled sample = %d, want ~2000", mid)
	}
}
