// Command aireceptionist is the Go port of AIReceptionist.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/emailtpl"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/health"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/livekit"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/modelcheck"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/retention"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/session"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/telephony"
)

const defaultConfigDir = "configs/businesses"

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

// cmdConfig keeps the pre-Cobra entry point used by tests.
func cmdConfig(args []string) int {
	if len(args) > 0 && args[0] == "check" {
		args = args[1:]
	}
	return runConfigCheck(nil, args)
}

type checkResult struct {
	path     string
	name     string
	err      error
	warnings []string
}

func runConfigCheck(cmd *cobra.Command, paths []string) int {
	if len(paths) == 0 {
		dir := defaultConfigDir
		if cmd != nil {
			dir = resolveConfigDir(cmd)
		}
		paths = configPaths(dir, "")
	}
	code := 0
	var results []checkResult
	for _, p := range paths {
		cfg, err := config.Load(p)
		if err != nil {
			results = append(results, checkResult{path: p, err: err})
			code = 1
			continue
		}
		results = append(results, checkResult{path: p, name: cfg.Business.Name, warnings: cfg.Warnings})
	}
	printConfigCheck(cmd, results)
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

func runRetention(dir, business string, dry bool) int {
	code := 0
	for _, p := range configPaths(dir, business) {
		cfg, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
			continue
		}
		res, err := retention.SweepBusiness(cfg, dry, time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
		for kind, files := range res {
			for _, f := range files {
				verb := "deleted"
				if dry {
					verb = "would delete"
				}
				fmt.Printf("[%s] %s %s: %s\n", cfg.Business.Name, verb, kind, f)
			}
		}
	}
	return code
}

func runMessages(dir, business string) int {
	for _, p := range configPaths(dir, business) {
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

func runModelCheck(dir, business, status string) int {
	paths := configPaths(dir, strings.TrimSuffix(filepath.Base(business), ".yaml"))
	if business == "" {
		paths = configPaths(dir, "")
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
		res, err := modelcheck.Run(context.Background(), cfg, modelcheck.Options{StatusPath: status, Sender: sender})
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

func runServe(dir string) int {
	url, key, secret := settingValue(setLKURL), settingValue(setLKKey), settingValue(setLKSecret)
	if url == "" || key == "" || secret == "" {
		fmt.Fprintln(os.Stderr, "LIVEKIT_URL, LIVEKIT_API_KEY and LIVEKIT_API_SECRET are required")
		return 2
	}
	agentName := "receptionist"
	if v, ok := lookup(setAgentName); ok {
		agentName = v
	}
	log := slog.Default()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w := &livekit.Worker{URL: url, APIKey: key, APISecret: secret, AgentName: agentName, Logger: log}
	w.Handle = func(ctx context.Context, job livekit.Job) error {
		cfg, path, err := selectConfig(dir, job.Metadata)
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
		resolvedLLM, llmErr := resolveLLMConfig(nil, cfg)
		if llmErr != nil {
			log.Error("llm config failed", "err", llmErr)
			return llmErr
		}
		var genericLLM llm.Provider
		if provName := resolvedLLM.EffectiveProvider(); provName == llm.ProviderOpenAI || provName == llm.ProviderAnthropic {
			dialer, prov, err := buildCascadedDialer(resolvedLLM, cfg.Voice.VoiceID)
			if err != nil {
				log.Error("cascaded llm init failed", "provider", provName, "err", err)
				return err
			}
			genericLLM = prov
			deps.Model = dialer
			deps.ModelName = resolvedLLM.Model
		} else {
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
		}
		if cfg.Recording != nil && cfg.Recording.Enabled {
			deps.Recorder = &livekit.EgressRecorder{URL: url, APIKey: key, APISecret: secret, RoomName: job.RoomName, Config: *cfg.Recording}
		}
		if cfg.Email != nil && cfg.Email.Summary.IsEnabled() {
			if genericLLM != nil && os.Getenv(cfg.Email.Summary.APIKeyEnv) == "" {
				deps.Summarizer = llm.NewSummarizer(genericLLM)
			} else {
				effort := ""
				if cfg.Email.Summary.ReasoningEffort != nil {
					effort = *cfg.Email.Summary.ReasoningEffort
				}
				deps.Summarizer = &email.OpenAISummarizer{APIKey: os.Getenv(cfg.Email.Summary.APIKeyEnv), Model: modelcheck.ActiveModel(cfg.Email.Summary.Model, ""),
					ReasoningEffort: effort, Timeout: time.Duration(cfg.Email.Summary.TimeoutSeconds * float64(time.Second)), MaxChars: cfg.Email.Summary.MaxTranscriptChars}
			}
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
	pidFile := ""
	if os.Getenv(detachedEnv) != "" {
		var err error
		if pidFile, err = claimDetachedPID(); err != nil {
			fmt.Fprintln(os.Stderr, "could not write PID file:", err)
			return 1
		}
		defer removeOwnPIDFile(pidFile)
	}
	healthFile := health.File()
	health.Remove(healthFile) // a heartbeat left by an earlier run is not current
	w.Heartbeat = func() {
		if err := health.Touch(healthFile); err != nil {
			log.Warn("could not update health heartbeat file", "path", healthFile, "err", err)
		}
	}
	defer health.Remove(healthFile)
	log.Info("starting LiveKit agent worker", "agent_name", agentName)
	_ = w.Run(ctx)
	return 0
}

var _ telephony.Transport = (*livekit.RoomTransport)(nil)
