package cascade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
)

const (
	defaultDeepgramBaseURL        = "wss://api.deepgram.com"
	defaultDeepgramModel          = "nova-3"
	defaultDeepgramEndpointingMs  = 300
	defaultDeepgramUtteranceEndMs = 1000
)

// StreamingSTTEventType identifies events emitted by a StreamingSTTSession.
type StreamingSTTEventType string

const (
	STTEventSpeechStarted StreamingSTTEventType = "speech_started"
	STTEventInterim       StreamingSTTEventType = "interim"
	STTEventFinal         StreamingSTTEventType = "final"
	STTEventUtteranceEnd  StreamingSTTEventType = "utterance_end"
	STTEventError         StreamingSTTEventType = "error"
)

// StreamingSTTEvent is emitted asynchronously by a streaming STT provider.
type StreamingSTTEvent struct {
	Type        StreamingSTTEventType
	Text        string
	SpeechFinal bool
	Err         error
}

// StreamingSTTSession is a live bidirectional audio-to-transcript stream.
type StreamingSTTSession interface {
	SendAudio(ctx context.Context, pcm24k []byte) error
	Finalize(ctx context.Context) error
	Events() <-chan StreamingSTTEvent
	Close() error
}

// StreamingSTT opens live streaming transcription sessions with native
// endpointing and VAD events (replacing energy VAD when available).
type StreamingSTT interface {
	OpenStream(ctx context.Context) (StreamingSTTSession, error)
}

// DeepgramConfig configures the Deepgram streaming WebSocket STT client
// (https://developers.deepgram.com/reference/listen-live).
type DeepgramConfig struct {
	BaseURL        string
	Model          string
	Language       string
	SampleRate     int
	EndpointingMs  int
	UtteranceEndMs int
	APIKey         string
	APIKeyEnv      string
	APIKeyFile     string
	Timeout        time.Duration
	HTTPClient     *http.Client
}

// DeepgramSTT implements both StreamingSTT (for live calls with native VAD and
// endpointing) and STT (for batch transcription / 'stt test').
type DeepgramSTT struct {
	baseURL        string
	model          string
	language       string
	sampleRate     int
	endpointingMs  int
	utteranceEndMs int
	apiKey         string
	timeout        time.Duration
	httpClient     *http.Client
}

// NewDeepgramSTT constructs a Deepgram streaming STT client.
func NewDeepgramSTT(cfg DeepgramConfig) (*DeepgramSTT, error) {
	key, err := resolveSpeechAPIKey(cfg.APIKey, cfg.APIKeyFile, cfg.APIKeyEnv, "DEEPGRAM_API_KEY")
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultDeepgramBaseURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultDeepgramModel
	}
	sr := cfg.SampleRate
	if sr <= 0 {
		sr = sampleRate24k
	}
	ep := cfg.EndpointingMs
	if ep <= 0 {
		ep = defaultDeepgramEndpointingMs
	}
	ue := cfg.UtteranceEndMs
	if ue <= 0 {
		ue = defaultDeepgramUtteranceEndMs
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &DeepgramSTT{
		baseURL:        base,
		model:          model,
		language:       strings.TrimSpace(cfg.Language),
		sampleRate:     sr,
		endpointingMs:  ep,
		utteranceEndMs: ue,
		apiKey:         key,
		timeout:        timeout,
		httpClient:     cfg.HTTPClient,
	}, nil
}

func (d *DeepgramSTT) listenURL() (string, error) {
	base := d.baseURL
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("deepgram base_url: %w", err)
	}
	if !strings.HasSuffix(u.Path, "/v1/listen") {
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/listen"
	}
	q := u.Query()
	q.Set("model", d.model)
	q.Set("encoding", "linear16")
	q.Set("sample_rate", strconv.Itoa(d.sampleRate))
	q.Set("channels", "1")
	q.Set("interim_results", "true")
	q.Set("vad_events", "true")
	q.Set("smart_format", "true")
	q.Set("endpointing", strconv.Itoa(d.endpointingMs))
	q.Set("utterance_end_ms", strconv.Itoa(d.utteranceEndMs))
	if d.language != "" {
		q.Set("language", d.language)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// OpenStream dials Deepgram /v1/listen over WebSocket and starts reading
// interim/final transcripts, SpeechStarted VAD events, and UtteranceEnd events.
func (d *DeepgramSTT) OpenStream(ctx context.Context) (StreamingSTTSession, error) {
	wsURL, err := d.listenURL()
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	if d.apiKey != "" {
		hdr.Set("Authorization", "Token "+d.apiKey)
	}
	dialOpts := &websocket.DialOptions{
		HTTPHeader: hdr,
		HTTPClient: d.httpClient,
	}
	dialCtx, dialCancel := context.WithTimeout(ctx, d.timeout)
	defer dialCancel()

	conn, resp, err := websocket.Dial(dialCtx, wsURL, dialOpts)
	if err != nil {
		status := ""
		if resp != nil {
			status = fmt.Sprintf(" (HTTP %d)", resp.StatusCode)
		}
		return nil, fmt.Errorf("deepgram dial%s: %w", status, llm.RedactError(err, d.apiKey))
	}

	sctx, cancel := context.WithCancel(ctx)
	s := &deepgramStream{
		conn:       conn,
		sampleRate: d.sampleRate,
		apiKey:     d.apiKey,
		ctx:        sctx,
		cancel:     cancel,
		events:     make(chan StreamingSTTEvent, 64),
	}
	go s.readLoop()
	return s, nil
}

// Transcribe streams pcm24k through a short-lived Deepgram WebSocket session,
// sends Finalize + CloseStream, and returns the combined final transcript.
func (d *DeepgramSTT) Transcribe(ctx context.Context, pcm24k []byte) (string, error) {
	if len(pcm24k) == 0 {
		return "", nil
	}
	tctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	stream, err := d.OpenStream(tctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	// Stream in 100ms chunks (4800 bytes at 24kHz PCM16 mono).
	const chunkSize = 4800
	for off := 0; off < len(pcm24k); off += chunkSize {
		end := off + chunkSize
		if end > len(pcm24k) {
			end = len(pcm24k)
		}
		if err := stream.SendAudio(tctx, pcm24k[off:end]); err != nil {
			return "", err
		}
	}
	if err := stream.Finalize(tctx); err != nil {
		return "", err
	}

	var parts []string
	var lastInterim string
	for ev := range stream.Events() {
		switch ev.Type {
		case STTEventFinal:
			if t := strings.TrimSpace(ev.Text); t != "" {
				parts = append(parts, t)
			}
			if ev.SpeechFinal && len(parts) > 0 {
				return strings.Join(parts, " "), nil
			}
		case STTEventInterim:
			if t := strings.TrimSpace(ev.Text); t != "" {
				lastInterim = t
			}
		case STTEventUtteranceEnd:
			if len(parts) > 0 {
				return strings.Join(parts, " "), nil
			}
		case STTEventError:
			return "", ev.Err
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " "), nil
	}
	return lastInterim, nil
}

type deepgramStream struct {
	conn       *websocket.Conn
	sampleRate int
	apiKey     string
	ctx        context.Context
	cancel     context.CancelFunc
	events     chan StreamingSTTEvent
	wmu        sync.Mutex
	closeOnce  sync.Once
}

func (s *deepgramStream) Events() <-chan StreamingSTTEvent { return s.events }

func (s *deepgramStream) SendAudio(ctx context.Context, pcm24k []byte) error {
	if len(pcm24k) == 0 {
		return nil
	}
	payload := pcm24k
	if s.sampleRate != sampleRate24k {
		payload = ResamplePCM16(pcm24k, sampleRate24k, s.sampleRate)
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := s.conn.Write(ctx, websocket.MessageBinary, payload); err != nil {
		return llm.RedactError(err, s.apiKey)
	}
	return nil
}

func (s *deepgramStream) Finalize(ctx context.Context) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := s.conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Finalize"}`)); err != nil {
		return llm.RedactError(err, s.apiKey)
	}
	_ = s.conn.Write(ctx, websocket.MessageText, []byte(`{"type":"CloseStream"}`))
	return nil
}

func (s *deepgramStream) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.cancel()
		err = s.conn.Close(websocket.StatusNormalClosure, "closed")
	})
	return err
}

func (s *deepgramStream) emit(ev StreamingSTTEvent) {
	select {
	case s.events <- ev:
	case <-s.ctx.Done():
	}
}

type deepgramMsg struct {
	Type        string `json:"type"`
	IsFinal     bool   `json:"is_final"`
	SpeechFinal bool   `json:"speech_final"`
	Channel     struct {
		Alternatives []struct {
			Transcript string `json:"transcript"`
		} `json:"alternatives"`
	} `json:"channel"`
	Description string `json:"description"`
	Message     string `json:"message"`
}

func (s *deepgramStream) readLoop() {
	defer close(s.events)
	for {
		_, data, err := s.conn.Read(s.ctx)
		if err != nil {
			if s.ctx.Err() != nil {
				return
			}
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) && (closeErr.Code == websocket.StatusNormalClosure || closeErr.Code == websocket.StatusGoingAway) {
				return
			}
			if strings.Contains(err.Error(), "EOF") {
				return
			}
			s.emit(StreamingSTTEvent{Type: STTEventError, Err: llm.RedactError(err, s.apiKey)})
			return
		}
		var msg deepgramMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "SpeechStarted":
			s.emit(StreamingSTTEvent{Type: STTEventSpeechStarted})
		case "UtteranceEnd":
			s.emit(StreamingSTTEvent{Type: STTEventUtteranceEnd})
		case "Results":
			transcript := ""
			if len(msg.Channel.Alternatives) > 0 {
				transcript = strings.TrimSpace(msg.Channel.Alternatives[0].Transcript)
			}
			if msg.IsFinal {
				s.emit(StreamingSTTEvent{
					Type:        STTEventFinal,
					Text:        transcript,
					SpeechFinal: msg.SpeechFinal,
				})
			} else if transcript != "" {
				s.emit(StreamingSTTEvent{
					Type: STTEventInterim,
					Text: transcript,
				})
			}
		case "Error":
			desc := msg.Description
			if desc == "" {
				desc = msg.Message
			}
			if desc == "" {
				desc = "deepgram stream error"
			}
			s.emit(StreamingSTTEvent{Type: STTEventError, Err: errors.New(llm.Redact(desc, s.apiKey))})
			return
		}
	}
}
