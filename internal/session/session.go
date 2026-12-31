// Package session runs one phone call: it bridges the transport and the
// realtime model, executes tools, handles keypad input and idle safety nets,
// and finalizes call artifacts. It mirrors upstream agent.py + lifecycle.py.
package session

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/callmeta"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/dtmf"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/intakes"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/prompt"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/transcript"
)

// Deps are the collaborators a call needs.
type Deps struct {
	Config     *config.BusinessConfig
	Model      realtime.Dialer
	Transport  telephony.Transport
	Recorder   telephony.Recorder
	Dispatcher *messaging.Dispatcher
	Sender     email.Sender
	Summarizer email.Summarizer
	Calendar   booking.Calendar
	Logger     *slog.Logger
	Now        func() time.Time
	// KeypadTimeout is how long await_keypad_entry waits (default 30s).
	KeypadTimeout time.Duration
	// ModelName overrides the realtime model (e.g. after model check replacement).
	ModelName string
}

// Call is one call session.
type Call struct {
	d       Deps
	cfg     *config.BusinessConfig
	id      string
	meta    *callmeta.CallMetadata
	capture transcript.Capture
	model   realtime.Session
	ctx     context.Context
	log     *slog.Logger

	mu sync.Mutex

	messages      []messaging.Message
	intake        *intakes.Submission
	intakeFinal   bool
	offered       map[string]booking.Slot
	offerBatches  [][]string
	pendingPacket string // destination awaiting confirmation
	pendingKey    string
	bookingCaller string

	capture_    *dtmf.Buffer
	captureDone chan string
	captureQKey string
	lastDigit   string
	lastDigitAt time.Time
	dtmfBusy    bool

	away         bool
	silenceTimer *time.Timer
	awayTimer    *time.Timer
	recovering   bool
	recoveries   int

	// barge-in truncation state
	playItem      string                   // assistant item currently being played
	itemBytes     map[string]int           // audio bytes received per item
	itemQueued    map[string]time.Duration // unplayed audio queued ahead when the item started
	itemStarted   map[string]time.Time     // when the item's first audio was queued
	absoluteTimer *time.Timer
	maxTimer      *time.Timer
	unproductive  int
	toolThisTurn  bool
	ending        bool
	finalOnce     sync.Once
	finalDone     chan struct{}
	goodbye       string
}

// New creates a call.
func New(d Deps, callID string) *Call {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.KeypadTimeout == 0 {
		d.KeypadTimeout = 30 * time.Second
	}
	c := &Call{d: d, cfg: d.Config, id: callID, log: d.Logger, offered: map[string]booking.Slot{}, finalDone: make(chan struct{})}
	c.meta = callmeta.New(callID, d.Config.Business.Name, d.Transport.CallerPhone(), d.Now())
	return c
}

// Metadata returns call metadata (after Run, finalized).
func (c *Call) Metadata() *callmeta.CallMetadata { return c.meta }

func (c *Call) recordingEnabled() bool {
	return c.cfg.Recording != nil && c.cfg.Recording.Enabled && c.d.Recorder != nil
}

func (c *Call) dtmfListening() bool {
	return (c.cfg.Dtmf != nil && c.cfg.Dtmf.Enabled) || c.cfg.Intakes.HasDTMFQuestions()
}

// Run executes the call until it ends, then finalizes artifacts.
func (c *Call) Run(ctx context.Context) error {
	c.ctx = ctx
	if c.recordingEnabled() {
		if err := c.d.Recorder.Start(ctx, c.id); err != nil {
			c.log.Error("recording start failed", "err", err)
			c.meta.RecordingFailed = true
		}
	}
	modelName := c.cfg.Voice.Model
	if c.d.ModelName != "" {
		modelName = c.d.ModelName
	}
	ms, err := c.d.Model.Dial(ctx, realtime.SessionConfig{
		Instructions:            prompt.BuildSystemPrompt(c.cfg),
		Voice:                   c.cfg.Voice.VoiceID,
		Model:                   modelName,
		Tools:                   ToolDefs(c.cfg),
		ReasoningEffort:         derefStr(c.cfg.Voice.ReasoningEffort),
		MaxResponseOutputTokens: derefInt(c.cfg.Voice.MaxResponseOutputTokens),
	})
	if err != nil {
		c.finalize()
		return fmt.Errorf("model connect: %w", err)
	}
	c.model = ms
	defer ms.Close()

	// Greeting: consent preamble first when recording with preamble enabled.
	var greet []string
	if c.recordingEnabled() && c.cfg.Recording.ConsentPreamble.IsEnabled() {
		greet = append(greet, c.cfg.Recording.ConsentPreamble.Text)
	}
	greet = append(greet, c.cfg.Greeting)
	_ = ms.Speak(ctx, strings.Join(greet, " "))
	c.restartAway()
	defer c.stopAway()

	idle := c.cfg.Voice.Idle
	if idle.MaxCallDurationSeconds != nil {
		c.mu.Lock()
		c.maxTimer = time.AfterFunc(time.Duration(*idle.MaxCallDurationSeconds)*time.Second, func() {
			c.endByAgent("max_duration_reached", false)
		})
		c.mu.Unlock()
		defer c.maxTimer.Stop()
	}
	if idle.AbsoluteSilenceSeconds != nil {
		c.resetAbsolute()
		defer func() {
			c.mu.Lock()
			if c.absoluteTimer != nil {
				c.absoluteTimer.Stop()
			}
			c.mu.Unlock()
		}()
	}

	audioIn := c.d.Transport.AudioIn()
	dtmfIn := c.d.Transport.DTMFIn()
	events := ms.Events()
	for {
		select {
		case <-ctx.Done():
			c.finalize()
			return ctx.Err()
		case <-c.d.Transport.Done():
			c.finalize()
			return nil
		case pcm, ok := <-audioIn:
			if ok && len(pcm) > 0 {
				_ = ms.SendAudio(ctx, pcm)
			}
		case k, ok := <-dtmfIn:
			if ok {
				c.callerActive() // keypad input counts as caller activity
				c.onDTMF(k)
			}
		case ev, ok := <-events:
			if !ok {
				c.finalize()
				return nil
			}
			c.onModelEvent(ev)
		}
	}
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
func derefInt(i *int) int {
	if i == nil {
		return 0
	}
	return *i
}

func (c *Call) resetAbsolute() {
	idle := c.cfg.Voice.Idle
	if idle.AbsoluteSilenceSeconds == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.absoluteTimer != nil {
		c.absoluteTimer.Stop()
	}
	c.absoluteTimer = time.AfterFunc(time.Duration(*idle.AbsoluteSilenceSeconds)*time.Second, func() {
		c.scheduleSilence("absolute")
	})
}

// restartAway (re)starts the away_seconds countdown. When it expires the caller
// is treated as "away" (LiveKit's user_state in the original) and the grace
// timer starts.
func (c *Call) restartAway() {
	idle := c.cfg.Voice.Idle
	if !idle.SilenceEnabled() {
		return
	}
	away := idle.AwaySeconds
	if away <= 0 {
		away = 15
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.awayTimer != nil {
		c.awayTimer.Stop()
	}
	c.awayTimer = time.AfterFunc(time.Duration(away*float64(time.Second)), func() {
		c.mu.Lock()
		c.away = true
		c.mu.Unlock()
		c.scheduleSilence("user_state")
	})
}

func (c *Call) stopAway() {
	c.mu.Lock()
	if c.awayTimer != nil {
		c.awayTimer.Stop()
	}
	c.mu.Unlock()
}

// callerActive cancels any pending silence hangup and restarts the away countdown.
func (c *Call) callerActive() {
	c.cancelSilence()
	c.mu.Lock()
	c.away = false
	c.mu.Unlock()
	c.restartAway()
}

func (c *Call) scheduleSilence(source string) {
	idle := c.cfg.Voice.Idle
	if !idle.SilenceEnabled() {
		return
	}
	c.mu.Lock()
	if c.silenceTimer != nil {
		c.silenceTimer.Stop()
	}
	grace := time.Duration(idle.SilenceGraceSeconds * float64(time.Second))
	if source == "absolute" {
		grace = 0
	}
	c.silenceTimer = time.AfterFunc(grace, func() {
		if source == "user_state" {
			c.mu.Lock()
			stillAway := c.away
			c.mu.Unlock()
			if !stillAway {
				return
			}
		}
		c.endByAgent("silence_timeout", true)
	})
	c.mu.Unlock()
}

func (c *Call) cancelSilence() {
	c.mu.Lock()
	if c.silenceTimer != nil {
		c.silenceTimer.Stop()
		c.silenceTimer = nil
	}
	c.mu.Unlock()
}

func (c *Call) onModelEvent(ev realtime.Event) {
	switch ev.Type {
	case realtime.EventAudio:
		c.notePlayedItem(ev.ItemID, len(ev.Audio))
		_ = c.d.Transport.Play(ev.Audio)
	case realtime.EventSpeechStarted:
		c.truncateOnBargeIn()
		c.d.Transport.ClearPlayback()
		c.callerActive()
	case realtime.EventUserTranscript:
		text := strings.TrimSpace(ev.Text)
		if text == "" {
			return
		}
		c.capture.Add(transcript.Segment{Role: "caller", Text: text})
		c.callerActive()
		c.resetAbsolute()
		c.mu.Lock()
		c.toolThisTurn = false
		c.mu.Unlock()
	case realtime.EventAgentTranscript:
		c.capture.Add(transcript.Segment{Role: "agent", Text: ev.Text})
		c.scoreUnproductive(ev.Text)
	case realtime.EventToolCall:
		c.mu.Lock()
		c.toolThisTurn = true
		c.mu.Unlock()
		go c.runTool(ev)
	case realtime.EventError:
		c.log.Warn("realtime error", "err", ev.Err)
		c.recoverRealtime(ev.Err)
	case realtime.EventClosed:
		c.log.Info("realtime session closed", "err", ev.Err)
		c.finalize()
		_ = c.d.Transport.Hangup(context.Background())
	}
}

var recoverableHints = []string{"rate_limit", "response failed", "server_error", "active response"}

const maxRealtimeRecoveries = 3

// recoverRealtime mirrors upstream _RealtimeRecovery: after a recoverable
// realtime error it says a short filler and asks the model to respond again,
// collapsing bursts into one attempt and capping attempts per call.
func (c *Call) recoverRealtime(err error) {
	if err == nil {
		return
	}
	msg := strings.ToLower(err.Error())
	ok := false
	for _, h := range recoverableHints {
		if strings.Contains(msg, h) {
			ok = true
			break
		}
	}
	if !ok {
		return
	}
	c.mu.Lock()
	if c.recovering || c.recoveries >= maxRealtimeRecoveries || c.ending {
		c.mu.Unlock()
		return
	}
	c.recovering = true
	c.recoveries++
	n := c.recoveries
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			c.recovering = false
			c.mu.Unlock()
		}()
		_ = c.model.Speak(c.ctx, "One moment.")
		time.Sleep(800 * time.Millisecond)
		_ = c.model.CreateResponse(c.ctx)
		c.log.Info("realtime recovery: re-triggered model response", "attempt", n, "max", maxRealtimeRecoveries)
	}()
}

func (c *Call) scoreUnproductive(text string) {
	idle := c.cfg.Voice.Idle
	if !idle.UnproductiveEnabled() {
		return
	}
	lower := strings.ToLower(text)
	c.mu.Lock()
	productive := c.toolThisTurn
	if !productive {
		matched := false
		for _, p := range idle.UnproductivePhrases {
			if strings.Contains(lower, strings.ToLower(p)) {
				matched = true
				break
			}
		}
		if matched {
			c.unproductive++
		} else {
			c.unproductive = 0
		}
	} else {
		c.unproductive = 0
	}
	exhausted := c.unproductive >= idle.UnproductiveTurnThreshold
	c.mu.Unlock()
	if exhausted {
		c.endByAgent("unproductive_turns_exhausted", true)
	}
}

// endByAgent records an agent-initiated end and hangs up in the background.
func (c *Call) endByAgent(reason string, speakGoodbye bool) {
	c.mu.Lock()
	if c.ending {
		c.mu.Unlock()
		return
	}
	c.ending = true
	c.mu.Unlock()
	c.meta.AgentEndReason = strp(reason)
	c.meta.AddOutcome("agent_ended")
	go func() {
		if speakGoodbye {
			_ = c.model.Speak(c.ctx, "Thank you for calling. Goodbye.")
			time.Sleep(3 * time.Second)
		} else {
			c.d.Transport.WaitPlayout(c.ctx)
			time.Sleep(500 * time.Millisecond)
		}
		c.finalize()
		_ = c.d.Transport.Hangup(context.Background())
	}()
}

func strp(s string) *string { return &s }

// ---- DTMF ----

func (c *Call) onDTMF(k telephony.DTMF) {
	if k.Participant != "" && c.d.Transport.CallerIdentity() != "" && k.Participant != c.d.Transport.CallerIdentity() {
		return
	}
	c.cancelSilence()
	c.mu.Lock()
	if buf := c.capture_; buf != nil {
		st := buf.AddKey(k.Digit)
		digits := buf.Digits()
		done := c.captureDone
		if st == dtmf.Complete {
			c.capture_ = nil
			c.captureDone = nil
		}
		c.mu.Unlock()
		c.recordDTMF(k.Digit, "intake_capture", "", "intake_capture", "")
		if st == dtmf.Complete && done != nil {
			select {
			case done <- digits:
			default:
			}
		}
		return
	}
	menu := c.cfg.Dtmf
	if menu == nil || !menu.Enabled {
		c.mu.Unlock()
		return
	}
	now := c.d.Now()
	if k.Digit == c.lastDigit && now.Sub(c.lastDigitAt) < 1500*time.Millisecond {
		c.mu.Unlock()
		c.recordDTMF(k.Digit, "", "", "debounced", "")
		return
	}
	c.lastDigit, c.lastDigitAt = k.Digit, now
	if c.dtmfBusy {
		c.mu.Unlock()
		c.recordDTMF(k.Digit, "", "", "suppressed_in_flight", "")
		return
	}
	action, ok := menu.Digits[k.Digit]
	if !ok {
		c.mu.Unlock()
		c.recordDTMF(k.Digit, "", "", "unmapped", "")
		return
	}
	c.dtmfBusy = true
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			c.dtmfBusy = false
			c.mu.Unlock()
		}()
		c.runMenuAction(k.Digit, action)
	}()
}

func (c *Call) recordDTMF(digit, action, target, status, errMsg string) {
	r := callmeta.DtmfEventRecord{Digit: digit, Status: status, Timestamp: c.d.Now().UTC().Format(time.RFC3339Nano)}
	if action != "" {
		r.Action = strp(action)
	}
	if target != "" {
		r.Target = strp(target)
	}
	if errMsg != "" {
		r.Error = strp(errMsg)
	}
	c.mu.Lock()
	c.meta.DtmfEvents = append(c.meta.DtmfEvents, r)
	c.mu.Unlock()
}

func (c *Call) runMenuAction(digit string, a config.DtmfActionConfig) {
	ack := a.AcknowledgmentEn
	switch a.Action {
	case "transfer":
		target := ""
		if a.Routing != nil {
			target = *a.Routing
		}
		if ack != "" {
			_ = c.model.Speak(c.ctx, ack)
			time.Sleep(1500 * time.Millisecond)
		}
		res := c.transfer(target)
		status := "executed"
		if strings.HasPrefix(res, "Transfer failed") || strings.Contains(res, "not available") {
			status = "failed"
		}
		c.recordDTMF(digit, "transfer", target, status, "")
	case "take_message":
		if ack == "" {
			ack = "Sure, please tell me your name, callback number, and your message."
		}
		_ = c.model.Speak(c.ctx, ack)
		c.recordDTMF(digit, "take_message", "", "executed", "")
	case "end_call":
		c.recordDTMF(digit, "end_call", "", "executed", "")
		c.mu.Lock()
		c.ending = true
		c.mu.Unlock()
		c.meta.AgentEndReason = strp("caller_goodbye")
		c.meta.AddOutcome("agent_ended")
		if ack != "" {
			_ = c.model.Speak(c.ctx, ack)
			time.Sleep(2 * time.Second)
		}
		c.finalize()
		_ = c.d.Transport.Hangup(context.Background())
	case "repeat_menu":
		if c.cfg.Dtmf.MenuAnnouncementEn != nil {
			_ = c.model.Speak(c.ctx, *c.cfg.Dtmf.MenuAnnouncementEn)
		}
		c.recordDTMF(digit, "repeat_menu", "", "executed", "")
	}
}

// transfer performs a transfer to a routing entry by name.
func (c *Call) transfer(department string) string {
	if c.cfg.Agent.Mode == "intake_only" {
		return "Transfers are not available. Offer to take a message with the caller's name and callback number instead."
	}
	r := c.cfg.RoutingByName(department)
	if r == nil {
		var names []string
		for _, e := range c.cfg.Routing {
			names = append(names, e.Name)
		}
		return "No department named '" + department + "'. Available departments: " + strings.Join(names, ", ")
	}
	uri := c.cfg.Sip.TransferURI(r.Number)
	if err := c.d.Transport.Transfer(c.ctx, uri); err != nil {
		c.log.Error("transfer failed", "err", err)
		return "Transfer failed. Apologize and offer to take a message."
	}
	c.meta.TransferTarget = strp(r.Name)
	c.meta.AddOutcome("transferred")
	return "Transferring to " + r.Name + "."
}
