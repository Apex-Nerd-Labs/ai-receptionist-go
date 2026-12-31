// Command aireceptionist is the Go port of AIReceptionist.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/emailtpl"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/livekit"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/modelcheck"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/retention"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/session"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

const defaultConfigDir = "configs/businesses"

func usage() {
	fmt.Fprint(os.Stderr, `aireceptionist - AI phone receptionist (Go port of kirklandsig/AIReceptionist)

Usage:
  aireceptionist serve [--config-dir DIR]            Run as a LiveKit agent worker (real calls)
  aireceptionist demo [--scenario NAME] [--out DIR]  Run scripted calls offline with mock providers
  aireceptionist config check [FILE...]             Load and validate business YAML files
  aireceptionist retention sweep [--dry-run] [--business NAME]
  aireceptionist messages list-failures [--business NAME]
  aireceptionist model-check [--business NAME]
  aireceptionist booking setup BUSINESS [--no-browser]  Google Calendar OAuth consent (writes secrets/BUSINESS/google-calendar-oauth.json)
  aireceptionist tools                              List the function tools for each business

Environment: see .env.example. A .env file in the working directory is loaded
if present (existing environment variables win).
`)
}

// loadDotenv loads KEY=VALUE lines from .env without overriding the environment.
func loadDotenv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

func configPaths(dir, business string) []string {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	sort.Strings(paths)
	if business != "" {
		var out []string
		for _, p := range paths {
			if strings.TrimSuffix(filepath.Base(p), ".yaml") == business {
				out = append(out, p)
			}
		}
		return out
	}
	return paths
}

// selectConfig picks a business config: job metadata "config", then
// RECEPTIONIST_CONFIG, then the first YAML.
func selectConfig(dir, metadata string) (*config.BusinessConfig, string, error) {
	name := ""
	if metadata != "" {
		var m map[string]any
		if json.Unmarshal([]byte(metadata), &m) == nil {
			if c, ok := m["config"].(string); ok {
				name = c
			}
		}
	}
	if name == "" {
		name = os.Getenv("RECEPTIONIST_CONFIG")
	}
	var path string
	if name != "" {
		name = strings.TrimSuffix(filepath.Base(name), ".yaml")
		path = filepath.Join(dir, name+".yaml")
	} else {
		paths := configPaths(dir, "")
		if len(paths) == 0 {
			return nil, "", fmt.Errorf("no config files found in %s", dir)
		}
		path = paths[0]
	}
	cfg, err := config.Load(path)
	return cfg, path, err
}

func buildDispatcher(cfg *config.BusinessConfig, sender email.Sender) *messaging.Dispatcher {
	d := &messaging.Dispatcher{BusinessName: cfg.Business.Name, FailuresDir: messaging.FailuresDir(cfg.Messages.Channels, cfg.Business.Name)}
	for _, ch := range cfg.Messages.Channels {
		switch ch.Type {
		case "file":
			d.Channels = append(d.Channels, messaging.ChannelConfig{Type: "file", Channel: &messaging.FileChannel{Dir: ch.FilePath}})
		case "webhook":
			d.Channels = append(d.Channels, messaging.ChannelConfig{Type: "webhook", Channel: &messaging.WebhookChannel{URL: ch.URL, Headers: ch.Headers}})
		case "email":
			if sender == nil || cfg.Email == nil {
				continue
			}
			incT := ch.IncludeTranscript == nil || *ch.IncludeTranscript
			incR := ch.IncludeRecordingLink == nil || *ch.IncludeRecordingLink
			from := cfg.Email.From
			to := ch.To
			d.Channels = append(d.Channels, messaging.ChannelConfig{Type: "email", Channel: &messaging.EmailChannel{
				To: to, From: from, Sender: sender, IncludeTranscript: incT, IncludeRecordingLink: incR,
				Build: func(to []string, m messaging.Message, c messaging.Context, it, ir bool) email.Message {
					attached := c.TranscriptMarkdownPath != "" || c.TranscriptJSONPath != ""
					s, t, h := emailtpl.BuildMessageEmail(m, c, it, ir, attached)
					return email.Message{From: from, To: to, Subject: s, Text: t, HTML: h}
				},
			}})
		}
	}
	return d
}

func main() {
	loadDotenv(".env")
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var code int
	switch os.Args[1] {
	case "serve", "start", "dev":
		code = cmdServe(os.Args[2:])
	case "demo":
		code = cmdDemo(os.Args[2:])
	case "config":
		code = cmdConfig(os.Args[2:])
	case "retention":
		code = cmdRetention(os.Args[2:])
	case "messages":
		code = cmdMessages(os.Args[2:])
	case "model-check":
		code = cmdModelCheck(os.Args[2:])
	case "booking":
		code = cmdBooking(os.Args[2:])
	case "tools":
		code = cmdTools(os.Args[2:])
	case "-h", "--help", "help":
		usage()
	default:
		usage()
		code = 2
	}
	os.Exit(code)
}

func cmdConfig(args []string) int {
	if len(args) > 0 && args[0] == "check" {
		args = args[1:]
	}
	paths := args
	if len(paths) == 0 {
		paths = configPaths(defaultConfigDir, "")
	}
	code := 0
	for _, p := range paths {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", p, err)
			code = 1
			continue
		}
		fmt.Printf("OK   %s (%s)\n", p, cfg.Business.Name)
		for _, w := range cfg.Warnings {
			fmt.Printf("     warning: %s\n", w)
		}
	}
	return code
}

func cmdTools(args []string) int {
	for _, p := range configPaths(defaultConfigDir, "") {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		var names []string
		for _, t := range session.ToolDefs(cfg) {
			names = append(names, t.Name)
		}
		fmt.Printf("%s: %s\n", filepath.Base(p), strings.Join(names, ", "))
	}
	return 0
}

func cmdRetention(args []string) int {
	if len(args) > 0 && args[0] == "sweep" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("retention sweep", flag.ExitOnError)
	dry := fs.Bool("dry-run", false, "list files without deleting")
	business := fs.String("business", "", "business config stem")
	dir := fs.String("config-dir", defaultConfigDir, "config directory")
	_ = fs.Parse(args)
	code := 0
	for _, p := range configPaths(*dir, *business) {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
			continue
		}
		res, err := retention.SweepBusiness(cfg, *dry, time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
		for kind, files := range res {
			for _, f := range files {
				verb := "deleted"
				if *dry {
					verb = "would delete"
				}
				fmt.Printf("[%s] %s %s: %s\n", cfg.Business.Name, verb, kind, f)
			}
		}
	}
	return code
}

func cmdMessages(args []string) int {
	if len(args) > 0 && args[0] == "list-failures" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("messages list-failures", flag.ExitOnError)
	business := fs.String("business", "", "business config stem")
	dir := fs.String("config-dir", defaultConfigDir, "config directory")
	_ = fs.Parse(args)
	for _, p := range configPaths(*dir, *business) {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		fd := messaging.FailuresDir(cfg.Messages.Channels, cfg.Business.Name)
		files, _ := filepath.Glob(filepath.Join(fd, "*.json"))
		sort.Strings(files)
		fmt.Printf("[%s] %d failure record(s) in %s\n", cfg.Business.Name, len(files), fd)
		for _, f := range files {
			b, _ := os.ReadFile(f)
			var rec struct {
				FailedAt string `json:"failed_at"`
				Channel  string `json:"channel"`
				Message  struct {
					CallerName string `json:"caller_name"`
				} `json:"message"`
			}
			_ = json.Unmarshal(b, &rec)
			fmt.Printf("  %s  channel=%s  caller=%s  file=%s\n", rec.FailedAt, rec.Channel, rec.Message.CallerName, filepath.Base(f))
		}
	}
	return 0
}

func cmdModelCheck(args []string) int {
	fs := flag.NewFlagSet("model-check", flag.ExitOnError)
	business := fs.String("business", os.Getenv("RECEPTIONIST_CONFIG"), "business config stem")
	dir := fs.String("config-dir", defaultConfigDir, "config directory")
	status := fs.String("status", modelcheck.StatusPath, "status file")
	_ = fs.Parse(args)
	paths := configPaths(*dir, strings.TrimSuffix(filepath.Base(*business), ".yaml"))
	if *business == "" {
		paths = configPaths(*dir, "")
	}
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "no config found")
		return 2
	}
	code := 0
	for _, p := range paths {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 2
			continue
		}
		var sender email.Sender
		if cfg.Email != nil {
			sender, _ = email.NewSender(cfg.Email)
		}
		res, err := modelcheck.Run(context.Background(), cfg, modelcheck.Options{StatusPath: *status, Sender: sender})
		if err != nil {
			fmt.Fprintln(os.Stderr, "model check error:", err)
			code = 2
		}
		stem := strings.TrimSuffix(filepath.Base(p), ".yaml")
		for _, h := range res.Healthy {
			fmt.Printf("[%s] %s\n", stem, h)
		}
		for _, n := range res.Notices {
			fmt.Printf("[%s] %s\n", stem, n.Text)
			if n.Problem && code == 0 {
				code = 1
			}
		}
	}
	return code
}

func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("config-dir", defaultConfigDir, "config directory")
	_ = fs.Parse(args)
	url, key, secret := os.Getenv("LIVEKIT_URL"), os.Getenv("LIVEKIT_API_KEY"), os.Getenv("LIVEKIT_API_SECRET")
	if url == "" || key == "" || secret == "" {
		fmt.Fprintln(os.Stderr, "LIVEKIT_URL, LIVEKIT_API_KEY and LIVEKIT_API_SECRET are required")
		return 2
	}
	agentName := "receptionist"
	if v, ok := os.LookupEnv("RECEPTIONIST_AGENT_NAME"); ok {
		agentName = v
	}
	log := slog.Default()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w := &livekit.Worker{URL: url, APIKey: key, APISecret: secret, AgentName: agentName, Logger: log}
	w.Handle = func(ctx context.Context, job livekit.Job) error {
		cfg, path, err := selectConfig(*dir, job.Metadata)
		if err != nil {
			log.Error("config load failed", "err", err)
			return err
		}
		log.Info("handling call", "job", job.ID, "config", path)
		rt := &livekit.RoomTransport{URL: job.URL, Token: job.Token, RoomName: job.RoomName, APIKey: key, APISecret: secret, Logger: log}
		if err := rt.Connect(ctx); err != nil {
			log.Error("room connect failed", "err", err)
			return err
		}
		defer rt.Close()
		var sender email.Sender
		if cfg.Email != nil {
			sender, err = email.NewSender(cfg.Email)
			if err != nil {
				log.Error("email sender", "err", err)
			}
		}
		deps := session.Deps{Config: cfg, Transport: rt, Dispatcher: buildDispatcher(cfg, sender), Sender: sender, Logger: log}
		voiceKey := os.Getenv("OPENAI_API_KEY")
		if a := cfg.Voice.Auth; a != nil && a.Type == "api_key" && a.Env != "" {
			voiceKey = os.Getenv(a.Env)
		} else if a != nil && a.Type == "oauth_static" {
			if a.Token != "" {
				voiceKey = a.Token
			} else {
				voiceKey = os.Getenv(a.TokenEnv)
			}
		}
		deps.Model = &realtime.OpenAIDialer{APIKey: voiceKey}
		deps.ModelName = modelcheck.ActiveModel(cfg.Voice.Model, "")
		if cfg.Recording != nil && cfg.Recording.Enabled {
			deps.Recorder = &livekit.EgressRecorder{URL: url, APIKey: key, APISecret: secret, RoomName: job.RoomName, Config: *cfg.Recording}
		}
		if cfg.Email != nil && cfg.Email.Summary.IsEnabled() {
			effort := ""
			if cfg.Email.Summary.ReasoningEffort != nil {
				effort = *cfg.Email.Summary.ReasoningEffort
			}
			deps.Summarizer = &email.OpenAISummarizer{APIKey: os.Getenv(cfg.Email.Summary.APIKeyEnv), Model: modelcheck.ActiveModel(cfg.Email.Summary.Model, ""),
				ReasoningEffort: effort, Timeout: time.Duration(cfg.Email.Summary.TimeoutSeconds * float64(time.Second)), MaxChars: cfg.Email.Summary.MaxTranscriptChars}
		}
		if cfg.Calendar != nil && cfg.Calendar.Enabled {
			cal, err := booking.NewGoogleClient(*cfg.Calendar, "", "")
			if err != nil {
				log.Error("calendar client", "err", err)
			} else {
				deps.Calendar = cal
			}
		}
		call := session.New(deps, job.ID)
		if err := call.Run(ctx); err != nil && ctx.Err() == nil {
			log.Error("call ended with error", "err", err)
			return err
		}
		return nil
	}
	log.Info("starting LiveKit agent worker", "agent_name", agentName)
	_ = w.Run(ctx)
	return 0
}

var _ telephony.Transport = (*livekit.RoomTransport)(nil)
