package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/apex-nerd-labs/ai-receptionist-go/configs/businesses"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/session"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

// step is one scripted action in a demo scenario.
type step struct {
	user   string
	agent  string
	tool   string
	args   map[string]any
	expect string // substring expected in the tool result
	dtmf   string
	wait   time.Duration
}

type scenario struct {
	name   string
	config string
	// configDir overrides the embedded example configurations when customConfigDir is set.
	configDir       string
	customConfigDir bool
	setup           func(*config.BusinessConfig)
	steps           []step
	check           func(r *demoResult) error
}

type demoResult struct {
	emails    []email.Message
	transfers []string
	hungUp    bool
	outDir    string
	outcomes  []string
	toolOuts  []string
}

func ptr[T any](v T) *T { return &v }

func scenarios() []scenario {
	return []scenario{
		{
			name: "message", config: "example-dental",
			steps: []step{
				{user: "Hi, I'd like to leave a message for the office."},
				{tool: "take_message", args: map[string]any{"caller_name": "Jane Doe", "message": "Please call me about my cleaning.", "callback_number": "555-0100"}, expect: "Message saved"},
				{agent: "Thanks Jane, your message is saved."},
				{tool: "end_call", args: map[string]any{"reason": "caller_goodbye"}, expect: "ending the call", wait: 4500 * time.Millisecond},
			},
			check: func(r *demoResult) error {
				if len(r.emails) != 1 {
					return fmt.Errorf("expected 1 consolidated email, got %d", len(r.emails))
				}
				if !strings.Contains(r.emails[0].Text, "Please call me about my cleaning.") {
					return fmt.Errorf("email missing message text")
				}
				if !r.hungUp {
					return fmt.Errorf("expected agent hangup")
				}
				return expectFiles(filepath.Join(r.outDir, "messages", "acme-dental"), "message_*.json", 1)
			},
		},
		{
			name: "faq-transfer", config: "example-dental",
			steps: []step{
				{user: "Do you take insurance?"},
				{tool: "lookup_faq", args: map[string]any{"question": "insurance"}, expect: "Delta Dental"},
				{user: "Can you transfer me to billing?"},
				{tool: "transfer_call", args: map[string]any{"department": "Billing"}, expect: "Transferring to Billing"},
			},
			check: func(r *demoResult) error {
				if len(r.transfers) != 1 || r.transfers[0] != "tel:+15551234569" {
					return fmt.Errorf("expected transfer to tel:+15551234569, got %v", r.transfers)
				}
				return nil
			},
		},
		{
			name: "dtmf-menu", config: "example-dental",
			setup: func(c *config.BusinessConfig) {
				c.Dtmf = &config.DtmfConfig{Enabled: true, MenuAnnouncementEn: ptr("Press 1 for the front desk."), Digits: map[string]config.DtmfActionConfig{
					"1": {Action: "transfer", Routing: ptr("Front Desk"), AcknowledgmentEn: "One moment."},
				}}
			},
			steps: []step{{dtmf: "1"}, {wait: 2500 * time.Millisecond}},
			check: func(r *demoResult) error {
				if len(r.transfers) != 1 || r.transfers[0] != "tel:+15551234567" {
					return fmt.Errorf("expected keypad transfer to front desk, got %v", r.transfers)
				}
				return nil
			},
		},
		{
			name: "intake-keypad-packet", config: "example-workers-comp",
			setup: func(c *config.BusinessConfig) {
				c.Intakes = &config.IntakesConfig{Enabled: true, Submission: config.IntakeSubmissionConfig{FilePath: "./messages/example-workers-comp/intakes/"},
					CaseTypes: []config.IntakeCaseType{{Key: "example_intake", DisplayName: "Example case type", Questions: []config.IntakeQuestion{
						{Key: "caller_full_name", PromptEn: "Your full legal name?", Critical: true},
						{Key: "callback_number", PromptEn: "Best callback number?", Input: "dtmf", DtmfLength: ptr(10)},
					}}}}
				c.InfoPackets = &config.InfoPacketsConfig{Enabled: true, Packets: []config.InfoPacket{{Key: "welcome", DisplayName: "Welcome packet", EmailSubject: "Your welcome packet", EmailBody: "Thanks for contacting us."}}}
			},
			steps: []step{
				{tool: "record_intake_answer", args: map[string]any{"case_type": "example_intake", "question_key": "caller_full_name", "spoken_text": "John Smith"}, expect: "Answer recorded"},
				{tool: "finalize_intake", args: map[string]any{"caller_name": "John Smith", "callback_number": "5551234567"}, expect: "cannot be finalized"},
				{tool: "await_keypad_entry", args: map[string]any{"question_key": "callback_number"}, dtmf: "5551234567", expect: "5551234567"},
				{tool: "record_intake_answer", args: map[string]any{"case_type": "example_intake", "question_key": "callback_number", "spoken_text": "5551234567"}, expect: "Answer recorded"},
				{tool: "finalize_intake", args: map[string]any{"caller_name": "John Smith", "callback_number": "5551234567", "english_overview": "New client."}, expect: "Intake submitted"},
				{tool: "send_info_packet", args: map[string]any{"packet_key": "welcome", "destination": "john@example.com", "consent_confirmed": true}, expect: "Read this address back"},
				{tool: "send_info_packet", args: map[string]any{"packet_key": "welcome", "destination": "john@example.com", "destination_confirmed": true}, expect: "was sent"},
			},
			check: func(r *demoResult) error {
				if err := expectFiles(filepath.Join(r.outDir, "messages", "example-workers-comp", "intakes"), "*.final.json", 1); err != nil {
					return err
				}
				for _, m := range r.emails {
					if strings.Contains(m.Subject, "welcome packet") && len(m.To) == 1 && m.To[0] == "john@example.com" {
						return nil
					}
				}
				return fmt.Errorf("packet email not sent")
			},
		},
		{
			name: "booking", config: "example-dental",
			setup: func(c *config.BusinessConfig) {
				c.Calendar = &config.CalendarConfig{Enabled: true, CalendarID: "primary", Auth: config.CalendarAuth{Type: "service_account", ServiceAccountFile: "unused"},
					AppointmentDurationMinutes: 30, BufferMinutes: 15, BufferPlacement: "after", BookingWindowDays: 30, EarliestBookingHoursAhead: 2}
			},
			steps: []step{
				{tool: "check_availability", args: map[string]any{"preferred_date": "tomorrow", "preferred_time": "10am"}, expect: "iso="},
				{tool: "book_appointment", args: map[string]any{"caller_name": "Sam", "callback_number": "555-0111", "proposed_start_iso": "$FIRST_ISO"}, expect: "Appointment booked"},
			},
			check: func(r *demoResult) error {
				for _, o := range r.outcomes {
					if o == "appointment_booked" {
						return nil
					}
				}
				return fmt.Errorf("appointment_booked outcome missing: %v", r.outcomes)
			},
		},
	}
}

func expectFiles(dir, pattern string, n int) error {
	m, _ := filepath.Glob(filepath.Join(dir, pattern))
	if len(m) != n {
		return fmt.Errorf("expected %d file(s) matching %s in %s, got %d", n, pattern, dir, len(m))
	}
	return nil
}

func rebase(p, out string) string {
	p = strings.TrimPrefix(p, "./")
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(out, p)
}

func waitSent(ctx context.Context, m *realtime.MockSession, pred func(realtime.Sent) bool) (realtime.Sent, bool) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range m.Sent() {
			if pred(s) {
				return s, true
			}
		}
		select {
		case <-ctx.Done():
			return realtime.Sent{}, false
		case <-time.After(10 * time.Millisecond):
		}
	}
	return realtime.Sent{}, false
}

func runScenario(sc scenario, base string, verbose bool) (*demoResult, error) {
	out := filepath.Join(base, sc.name)
	_ = os.RemoveAll(out)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	t0 := time.Now()
	// Demo never contacts providers; satisfy ${VAR} references with placeholders
	// without reading any real secret from the environment.
	var source fs.FS = businesses.Examples
	configName := sc.config + ".yaml"
	if sc.customConfigDir {
		source = os.DirFS(sc.configDir)
	}
	if raw, rerr := fs.ReadFile(source, configName); rerr == nil {
		for _, name := range envRefs(string(raw)) {
			if os.Getenv(name) == "" {
				_ = os.Setenv(name, "demo-placeholder")
			}
		}
	}
	cfg, err := config.LoadFS(source, configName)
	if err != nil && sc.customConfigDir {
		return nil, fmt.Errorf("config directory %s: %w", sc.configDir, err)
	}
	if err != nil {
		return nil, err
	}
	if sc.setup != nil {
		sc.setup(cfg)
	}
	for i := range cfg.Messages.Channels {
		cfg.Messages.Channels[i].FilePath = rebase(cfg.Messages.Channels[i].FilePath, out)
	}
	if !hasFileChannel(cfg) {
		cfg.Messages.Channels = append(cfg.Messages.Channels, config.MessageChannel{Type: "file", FilePath: filepath.Join(out, "messages")})
	}
	if cfg.Transcripts == nil {
		cfg.Transcripts = &config.TranscriptsConfig{Enabled: true, Formats: []string{"json", "markdown"}}
	}
	cfg.Transcripts.Enabled = true
	if cfg.Transcripts.Storage.Path == "" {
		cfg.Transcripts.Storage = config.TranscriptStorageConfig{Type: "local", Path: "./transcripts/" + sc.config + "/"}
	}
	cfg.Transcripts.Storage.Path = rebase(cfg.Transcripts.Storage.Path, out)
	if cfg.Intakes != nil {
		cfg.Intakes.Submission.FilePath = rebase(cfg.Intakes.Submission.FilePath, out)
	}
	sender := &email.MemorySender{}
	if cfg.Email == nil {
		cfg.Email = &config.EmailConfig{From: "receptionist@example.com"}
	}
	cfg.Email.Triggers.OnCallEnd = true
	hasEmail := false
	for _, ch := range cfg.Messages.Channels {
		if ch.Type == "email" {
			hasEmail = true
		}
	}
	if !hasEmail {
		cfg.Messages.Channels = append(cfg.Messages.Channels, config.MessageChannel{Type: "email", To: []string{"staff@example.com"}})
	}
	// demo never uses real webhook/email transports
	var chans []config.MessageChannel
	for _, ch := range cfg.Messages.Channels {
		if ch.Type != "webhook" {
			chans = append(chans, ch)
		}
	}
	cfg.Messages.Channels = chans

	logw := io.Discard
	if verbose {
		logw = os.Stderr
	}
	log := slog.New(slog.NewTextHandler(logw, nil))
	tr := telephony.NewMockTransport("+15551230000")
	dialer := &realtime.MockDialer{}
	deps := session.Deps{Config: cfg, Model: dialer, Transport: tr, Dispatcher: buildDispatcher(cfg, sender), Sender: sender,
		Summarizer: email.MockSummarizer{Text: "Demo call summary."}, Calendar: &booking.MockCalendar{}, Logger: log}
	if cfg.Recording != nil && cfg.Recording.Enabled {
		deps.Recorder = &telephony.MockRecorder{Path: filepath.Join(out, "recording.mp4")}
	}
	call := session.New(deps, "demo-"+sc.name)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- call.Run(ctx) }()

	var model *realtime.MockSession
	for dialer.Count() == 0 && time.Since(t0) < 5*time.Second {
		time.Sleep(5 * time.Millisecond)
	}
	if dialer.Count() == 0 {
		return nil, fmt.Errorf("model was not dialed")
	}
	model = dialer.Session(0)
	if _, ok := waitSent(ctx, model, func(s realtime.Sent) bool { return s.Kind == "speak" }); !ok {
		return nil, fmt.Errorf("greeting not spoken")
	}

	res := &demoResult{outDir: out}
	firstISO := ""
	n := 0
	for _, st := range sc.steps {
		switch {
		case st.user != "":
			model.Emit(realtime.Event{Type: realtime.EventUserTranscript, Text: st.user})
		case st.agent != "":
			model.Emit(realtime.Event{Type: realtime.EventAgentTranscript, Text: st.agent})
		case st.tool != "":
			args := map[string]any{}
			for k, v := range st.args {
				if s, ok := v.(string); ok && s == "$FIRST_ISO" {
					v = firstISO
				}
				args[k] = v
			}
			b, _ := json.Marshal(args)
			n++
			id := fmt.Sprintf("demo-%d", n)
			model.Emit(realtime.Event{Type: realtime.EventToolCall, CallID: id, Name: st.tool, Arguments: string(b)})
			if st.dtmf != "" {
				time.Sleep(100 * time.Millisecond)
				for _, d := range st.dtmf {
					tr.Press(string(d))
					time.Sleep(20 * time.Millisecond)
				}
			}
			got, ok := waitSent(ctx, model, func(s realtime.Sent) bool { return s.Kind == "tool_result" && s.CallID == id })
			if !ok {
				return nil, fmt.Errorf("%s: no result from %s", sc.name, st.tool)
			}
			res.toolOuts = append(res.toolOuts, st.tool+": "+got.Text)
			if verbose {
				fmt.Printf("  %s -> %s\n", st.tool, strings.ReplaceAll(got.Text, "\n", " | "))
			}
			if st.expect != "" && !strings.Contains(got.Text, st.expect) {
				return nil, fmt.Errorf("%s: %s returned %q, expected to contain %q", sc.name, st.tool, got.Text, st.expect)
			}
			if i := strings.Index(got.Text, "[iso="); i >= 0 && firstISO == "" {
				rest := got.Text[i+5:]
				firstISO = rest[:strings.Index(rest, "]")]
			}
		case st.dtmf != "":
			for _, d := range st.dtmf {
				tr.Press(string(d))
			}
		}
		if st.wait > 0 {
			time.Sleep(st.wait)
		}
	}
	time.Sleep(100 * time.Millisecond)
	tr.Disconnect()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		return nil, fmt.Errorf("%s: call did not finish", sc.name)
	}
	res.emails = sender.Messages()
	res.transfers = tr.TransferList()
	res.hungUp = tr.IsHungUp()
	res.outcomes = call.Metadata().Outcomes
	// write sent emails for inspection
	for i, m := range res.emails {
		b, _ := json.MarshalIndent(map[string]any{"to": m.To, "subject": m.Subject, "text": m.Text}, "", "  ")
		_ = os.WriteFile(filepath.Join(out, fmt.Sprintf("sent_email_%d.json", i+1)), b, 0o644)
	}
	return res, sc.check(res)
}

func hasFileChannel(c *config.BusinessConfig) bool {
	for _, ch := range c.Messages.Channels {
		if ch.Type == "file" {
			return true
		}
	}
	return false
}

// cmdDemo keeps the pre-Cobra entry point used by tests.
func cmdDemo(args []string) int {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	name := fs.String("scenario", "all", "scenario name or 'all'")
	out := fs.String("out", "", "output directory (default: temp dir)")
	verbose := fs.Bool("v", false, "print tool results and logs")
	_ = fs.Parse(args)
	return runDemo(nil, *name, *out, *verbose)
}

// demoOutcome is the result of one scenario.
type demoOutcome struct {
	name    string
	res     *demoResult
	err     error
	logs    string
	elapsed time.Duration
}

func (o demoOutcome) line() string {
	if o.err != nil {
		return fmt.Sprintf("FAIL %-22s %v", o.name, o.err)
	}
	return fmt.Sprintf("PASS %-22s emails=%d transfers=%d outcomes=%v", o.name, len(o.res.emails), len(o.res.transfers), o.res.outcomes)
}

func (o demoOutcome) details() []string {
	var out []string
	if o.err != nil && o.res != nil {
		for _, t := range o.res.toolOuts {
			out = append(out, "     "+t)
		}
	}
	return out
}

func runDemo(cmd *cobra.Command, name, out string, verbose bool) int {
	base := out
	if base == "" {
		base, _ = os.MkdirTemp("", "aireceptionist-demo-")
	}
	custom := cmd != nil && cmd.Flags().Changed("config-dir")
	dir := ""
	if custom {
		dir, _ = cmd.Flags().GetString("config-dir")
		if dir == "" {
			fmt.Fprintln(os.Stderr, "--config-dir must not be empty")
			return 2
		}
	}
	var todo []scenario
	for _, sc := range scenarios() {
		if name == "all" || sc.name == name {
			sc.configDir, sc.customConfigDir = dir, custom
			todo = append(todo, sc)
		}
	}
	if len(todo) == 0 {
		fmt.Fprintf(os.Stderr, "unknown scenario %q\n", name)
		return 2
	}
	var failed int
	if useTUI(cmd) {
		n, err := runDemoScenariosTUI(todo, base, verbose)
		if err != nil {
			fmt.Fprintln(os.Stderr, "warning: TUI failed, using plain output:", err)
			failed = runDemoScenarios(cmd, todo, base, verbose, func(o demoOutcome) { printDemoOutcome(o, verbose) })
		} else {
			failed = n
		}
	} else {
		failed = runDemoScenarios(cmd, todo, base, verbose, func(o demoOutcome) {
			printDemoOutcome(o, verbose)
		})
	}
	fmt.Printf("artifacts: %s\n", base)
	if failed > 0 {
		return 1
	}
	return 0
}

// runDemoScenarios runs scenarios in order and reports each outcome to report.
func runDemoScenarios(cmd *cobra.Command, todo []scenario, base string, verbose bool, report func(demoOutcome)) int {
	failed := 0
	for _, sc := range todo {
		t0 := time.Now()
		res, err := runScenario(sc, base, verbose)
		if err != nil {
			failed++
		}
		report(demoOutcome{name: sc.name, res: res, err: err, elapsed: time.Since(t0)})
	}
	return failed
}

var envRefRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func envRefs(s string) []string {
	var out []string
	for _, m := range envRefRe.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}
