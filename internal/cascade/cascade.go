package cascade

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
)

const (
	// DefaultVADThreshold is the normalized RMS amplitude (0..1) above which an
	// incoming 24kHz PCM16 frame counts as speech.
	DefaultVADThreshold = 0.02
	// DefaultSilenceFrames is the number of consecutive quiet SendAudio frames
	// before ending an utterance and running STT.
	DefaultSilenceFrames = 15
)

// Dialer opens cascaded STT -> LLM -> TTS sessions implementing realtime.Dialer.
type Dialer struct {
	Provider      llm.Provider
	STT           STT
	StreamingSTT  StreamingSTT // optional: when set (or when STT implements StreamingSTT), replaces energy VAD
	TTS           TTS
	VADThreshold  float64
	SilenceFrames int
}

// NewDialer constructs a cascaded Dialer.
func NewDialer(provider llm.Provider, stt STT, tts TTS) *Dialer {
	return &Dialer{
		Provider:      provider,
		STT:           stt,
		TTS:           tts,
		VADThreshold:  DefaultVADThreshold,
		SilenceFrames: DefaultSilenceFrames,
	}
}

// Dial starts a cascaded session satisfying realtime.Session.
func (d *Dialer) Dial(ctx context.Context, cfg realtime.SessionConfig) (realtime.Session, error) {
	if d.Provider == nil {
		return nil, fmt.Errorf("cascade: llm provider is required")
	}
	if d.STT == nil && d.StreamingSTT == nil {
		return nil, fmt.Errorf("cascade: stt is required")
	}
	if d.TTS == nil {
		return nil, fmt.Errorf("cascade: tts is required")
	}
	vadThresh := d.VADThreshold
	if vadThresh <= 0 {
		vadThresh = DefaultVADThreshold
	}
	silenceFrames := d.SilenceFrames
	if silenceFrames <= 0 {
		silenceFrames = DefaultSilenceFrames
	}

	sctx, cancel := context.WithCancel(ctx)
	tools := make([]llm.ToolDef, 0, len(cfg.Tools))
	for _, t := range cfg.Tools {
		tools = append(tools, llm.ToolDef{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  t.Parameters,
		})
	}

	s := &Session{
		provider:      d.Provider,
		stt:           d.STT,
		tts:           d.TTS,
		system:        cfg.Instructions,
		voice:         cfg.Voice,
		tools:         tools,
		maxTokens:     cfg.MaxResponseOutputTokens,
		vadThreshold:  vadThresh,
		silenceFrames: silenceFrames,
		ctx:           sctx,
		cancel:        cancel,
		events:        make(chan realtime.Event, 128),
	}
	// Prefer native streaming STT (e.g. Deepgram) with endpointing/VAD events.
	// Fall back to local energy VAD + batch STT when unavailable or if opening fails.
	streamProvider := d.StreamingSTT
	if streamProvider == nil {
		if sp, ok := d.STT.(StreamingSTT); ok {
			streamProvider = sp
		}
	}
	if streamProvider != nil {
		if st, err := streamProvider.OpenStream(sctx); err == nil {
			s.sttStream = st
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.readSTTStream(st)
			}()
		} else if d.STT == nil {
			cancel()
			return nil, err
		}
	}
	return s, nil
}

// Session implements realtime.Session over a text LLM + STT + TTS pipeline.
type Session struct {
	provider      llm.Provider
	stt           STT
	sttStream     StreamingSTTSession
	tts           TTS
	system        string
	voice         string
	tools         []llm.ToolDef
	maxTokens     int
	vadThreshold  float64
	silenceFrames int

	ctx       context.Context
	cancel    context.CancelFunc
	events    chan realtime.Event
	closeOnce sync.Once
	wg        sync.WaitGroup

	histMu       sync.Mutex
	history      []llm.Message
	pendingTools map[string]struct{}

	turnMu     sync.Mutex
	turnCancel context.CancelFunc
	speaking   bool

	vadMu      sync.Mutex
	inSpeech   bool
	quietCount int
	speechBuf  []byte
	itemSeq    atomic.Int64
	closed     atomic.Bool
}

// Events returns the event stream consumed by internal/session.
func (s *Session) Events() <-chan realtime.Event { return s.events }

func (s *Session) emit(ev realtime.Event) {
	if s.closed.Load() {
		return
	}
	select {
	case s.events <- ev:
	case <-s.ctx.Done():
	}
}

// SendAudio feeds caller 24kHz PCM16 frames through energy VAD. Speech start
// triggers barge-in (cancelling any active LLM/TTS turn); speech end triggers
// STT transcription followed by an LLM -> TTS response turn.
func (s *Session) SendAudio(ctx context.Context, pcm []byte) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	if len(pcm) < 2 {
		return nil
	}
	if s.sttStream != nil {
		return s.sttStream.SendAudio(ctx, pcm)
	}
	rms := pcm16RMS(pcm)

	var utterance []byte
	var started, stopped bool

	s.vadMu.Lock()
	if rms >= s.vadThreshold {
		if !s.inSpeech {
			s.inSpeech = true
			started = true
		}
		s.quietCount = 0
		s.speechBuf = append(s.speechBuf, pcm...)
	} else if s.inSpeech {
		s.speechBuf = append(s.speechBuf, pcm...)
		s.quietCount++
		if s.quietCount >= s.silenceFrames {
			s.inSpeech = false
			s.quietCount = 0
			utterance = s.speechBuf
			s.speechBuf = nil
			stopped = true
		}
	}
	s.vadMu.Unlock()

	if started {
		s.cancelActiveTurn()
		s.emit(realtime.Event{Type: realtime.EventSpeechStarted})
	}
	if stopped && len(utterance) > 0 {
		s.emit(realtime.Event{Type: realtime.EventSpeechStopped})
		s.wg.Add(1)
		go func(buf []byte) {
			defer s.wg.Done()
			s.handleUtterance(buf)
		}(utterance)
	}
	return nil
}

func (s *Session) handleUtterance(pcm []byte) {
	text, err := s.stt.Transcribe(s.ctx, pcm)
	if err != nil {
		if s.ctx.Err() == nil {
			s.emit(realtime.Event{Type: realtime.EventError, Err: err})
		}
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.emit(realtime.Event{Type: realtime.EventUserTranscript, Text: text})
	s.histMu.Lock()
	s.history = append(s.history, llm.Message{Role: llm.RoleUser, Content: text})
	s.histMu.Unlock()
	s.startLLMTurn()
}

// SendToolResult records a tool output in conversation history and triggers the
// next LLM turn once all pending tool calls from the previous turn have
// returned results (matching realtime.OpenAIDialer semantics).
func (s *Session) SendToolResult(ctx context.Context, callID, output string) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	var triggerNext bool
	s.histMu.Lock()
	s.history = append(s.history, llm.Message{
		Role:       llm.RoleTool,
		ToolCallID: callID,
		Content:    output,
	})
	if len(s.pendingTools) > 0 {
		delete(s.pendingTools, callID)
		if len(s.pendingTools) == 0 {
			triggerNext = true
		}
	}
	s.histMu.Unlock()
	if triggerNext {
		s.startLLMTurn()
	}
	return nil
}

// Speak synthesizes verbatim text via TTS and records it as an assistant turn.
func (s *Session) Speak(ctx context.Context, text string) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	turnCtx := s.beginTurn()
	s.histMu.Lock()
	s.history = append(s.history, llm.Message{Role: llm.RoleAssistant, Content: text})
	s.histMu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.endTurn()
		itemID := fmt.Sprintf("item_%d", s.itemSeq.Add(1))
		err := s.tts.Synthesize(turnCtx, text, s.voice, func(pcm []byte) error {
			if turnCtx.Err() != nil {
				return turnCtx.Err()
			}
			s.emit(realtime.Event{Type: realtime.EventAudio, Audio: pcm, ItemID: itemID})
			return nil
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			s.emit(realtime.Event{Type: realtime.EventError, Err: err})
			return
		}
		if turnCtx.Err() == nil {
			s.emit(realtime.Event{Type: realtime.EventAgentTranscript, Text: text})
			s.emit(realtime.Event{Type: realtime.EventAudioDone})
			s.emit(realtime.Event{Type: realtime.EventResponseDone})
		}
	}()
	return nil
}

// CreateResponse triggers a new LLM -> TTS turn using the current history
// (used after tool results are delivered via SendToolResult).
func (s *Session) CreateResponse(ctx context.Context) error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	s.startLLMTurn()
	return nil
}

// CancelResponse cancels the currently active LLM/TTS turn.
func (s *Session) CancelResponse(ctx context.Context) error {
	s.cancelActiveTurn()
	return nil
}

// Truncate is a no-op for the cascaded pipeline because barge-in immediately
// cancels the active LLM/TTS context.
func (s *Session) Truncate(ctx context.Context, itemID string, audioEndMs int) error {
	return nil
}

// Close shuts down the session and waits for background workers before closing
// the events channel.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		s.cancelActiveTurn()
		if s.sttStream != nil {
			_ = s.sttStream.Close()
		}
		s.cancel()
		s.wg.Wait()
		close(s.events)
	})
	return nil
}

func (s *Session) beginTurn() context.Context {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	if s.turnCancel != nil {
		s.turnCancel()
	}
	tctx, cancel := context.WithCancel(s.ctx)
	s.turnCancel = cancel
	s.speaking = true
	return tctx
}

func (s *Session) endTurn() {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	s.speaking = false
}

func (s *Session) cancelActiveTurn() {
	s.turnMu.Lock()
	cancel := s.turnCancel
	s.turnCancel = nil
	s.speaking = false
	s.turnMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Session) startLLMTurn() {
	turnCtx := s.beginTurn()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.endTurn()
		s.runLLMTurn(turnCtx)
	}()
}

func (s *Session) runLLMTurn(turnCtx context.Context) {
	s.histMu.Lock()
	msgs := make([]llm.Message, len(s.history))
	copy(msgs, s.history)
	s.histMu.Unlock()

	stream, err := s.provider.Stream(turnCtx, llm.Request{
		System:    s.system,
		Messages:  msgs,
		Tools:     s.tools,
		MaxTokens: s.maxTokens,
	})
	if err != nil {
		if turnCtx.Err() == nil {
			s.emit(realtime.Event{Type: realtime.EventError, Err: err})
		}
		return
	}

	splitter := NewSentenceSplitter(0)
	itemID := fmt.Sprintf("item_%d", s.itemSeq.Add(1))
	var fullText strings.Builder
	var toolCalls []llm.ToolCall
	var emittedAudio bool

	speakSentence := func(sentence string) bool {
		if sentence == "" || turnCtx.Err() != nil {
			return turnCtx.Err() == nil
		}
		err := s.tts.Synthesize(turnCtx, sentence, s.voice, func(pcm []byte) error {
			if turnCtx.Err() != nil {
				return turnCtx.Err()
			}
			emittedAudio = true
			s.emit(realtime.Event{Type: realtime.EventAudio, Audio: pcm, ItemID: itemID})
			return nil
		})
		if err != nil {
			if !errors.Is(err, context.Canceled) && turnCtx.Err() == nil {
				s.emit(realtime.Event{Type: realtime.EventError, Err: err})
			}
			return false
		}
		return true
	}

	for ev := range stream {
		if turnCtx.Err() != nil {
			return
		}
		switch ev.Type {
		case llm.EventTextDelta:
			fullText.WriteString(ev.Text)
			for _, sentence := range splitter.Push(ev.Text) {
				if !speakSentence(sentence) {
					return
				}
			}
		case llm.EventToolCallDone:
			if ev.ToolCall != nil {
				toolCalls = append(toolCalls, *ev.ToolCall)
			}
		case llm.EventError:
			if ev.Err != nil && turnCtx.Err() == nil {
				s.emit(realtime.Event{Type: realtime.EventError, Err: ev.Err})
			}
			return
		}
	}

	if turnCtx.Err() != nil {
		return
	}

	if rem := splitter.Flush(); rem != "" {
		if !speakSentence(rem) {
			return
		}
	}

	text := strings.TrimSpace(fullText.String())
	if text != "" || len(toolCalls) > 0 {
		s.histMu.Lock()
		s.history = append(s.history, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   text,
			ToolCalls: toolCalls,
		})
		if len(toolCalls) > 0 {
			s.pendingTools = make(map[string]struct{}, len(toolCalls))
			for _, tc := range toolCalls {
				s.pendingTools[tc.ID] = struct{}{}
			}
		}
		s.histMu.Unlock()
	}

	if text != "" {
		s.emit(realtime.Event{Type: realtime.EventAgentTranscript, Text: text})
	}
	if emittedAudio {
		s.emit(realtime.Event{Type: realtime.EventAudioDone})
	}
	for _, tc := range toolCalls {
		s.emit(realtime.Event{
			Type:      realtime.EventToolCall,
			CallID:    tc.ID,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		})
	}
	s.emit(realtime.Event{Type: realtime.EventResponseDone, ToolCalls: len(toolCalls)})
}

func pcm16RMS(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		sample := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		v := float64(sample) / 32768.0
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

func (s *Session) readSTTStream(st StreamingSTTSession) {
	var parts []string
	flush := func() {
		if len(parts) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(parts, " "))
		parts = nil
		if text == "" {
			return
		}
		s.emit(realtime.Event{Type: realtime.EventSpeechStopped})
		s.emit(realtime.Event{Type: realtime.EventUserTranscript, Text: text})
		s.histMu.Lock()
		s.history = append(s.history, llm.Message{Role: llm.RoleUser, Content: text})
		s.histMu.Unlock()
		s.startLLMTurn()
	}

	for ev := range st.Events() {
		if s.ctx.Err() != nil {
			return
		}
		switch ev.Type {
		case STTEventSpeechStarted:
			s.cancelActiveTurn()
			s.emit(realtime.Event{Type: realtime.EventSpeechStarted})
		case STTEventInterim:
			s.turnMu.Lock()
			speaking := s.speaking
			s.turnMu.Unlock()
			if speaking && strings.TrimSpace(ev.Text) != "" {
				s.cancelActiveTurn()
				s.emit(realtime.Event{Type: realtime.EventSpeechStarted})
			}
		case STTEventFinal:
			if t := strings.TrimSpace(ev.Text); t != "" {
				parts = append(parts, t)
			}
			if ev.SpeechFinal {
				flush()
			}
		case STTEventUtteranceEnd:
			flush()
		case STTEventError:
			if ev.Err != nil && s.ctx.Err() == nil {
				s.emit(realtime.Event{Type: realtime.EventError, Err: ev.Err})
			}
		}
	}
}
