// Package modelcheck implements the daily OpenAI model check with alerts and
// automatic replacement, mirroring upstream receptionist/model_check.py.
package modelcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
)

// StatusPath is the default status file.
const StatusPath = "runtime/model_status.json"

type status struct {
	Replacements map[string]string `json:"replacements"`
	Sent         map[string]string `json:"sent"`
	CheckedAt    string            `json:"checked_at,omitempty"`
}

func readStatus(path string) status {
	st := status{Replacements: map[string]string{}, Sent: map[string]string{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	_ = json.Unmarshal(b, &st)
	if st.Replacements == nil {
		st.Replacements = map[string]string{}
	}
	if st.Sent == nil {
		st.Sent = map[string]string{}
	}
	return st
}

func writeStatus(path string, st status) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ActiveModel returns configured, or its recorded replacement.
func ActiveModel(configured, path string) string {
	if path == "" {
		path = StatusPath
	}
	if r := readStatus(path).Replacements[configured]; r != "" {
		return r
	}
	return configured
}

// Probe is the result of a live model test.
type Probe struct {
	OK     bool
	Gone   bool
	Detail string
}

// Client talks to OpenAI. URLs are overridable for tests.
type Client struct {
	APIBase      string // default https://api.openai.com/v1
	RealtimeBase string // default wss://api.openai.com/v1/realtime
	HTTP         *http.Client
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (c *Client) api() string {
	if c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return "https://api.openai.com/v1"
}

// ListModels returns model id -> shutdown date (nil if none).
func (c *Client) ListModels(ctx context.Context, key string) (map[string]*time.Time, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.api()+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("list models HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID       string `json:"id"`
			Shutdown string `json:"shutdown_date"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	out := map[string]*time.Time{}
	for _, m := range body.Data {
		var sd *time.Time
		if m.Shutdown != "" {
			if t, err := time.Parse("2006-01-02", m.Shutdown); err == nil {
				sd = &t
			}
		}
		out[m.ID] = sd
	}
	return out, nil
}

// ProbeSummary tests a chat model.
func (c *Client) ProbeSummary(ctx context.Context, key, model, effort string) Probe {
	body := map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": "Reply with OK."}}}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.api()+"/chat/completions", strings.NewReader(string(b)))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return Probe{Detail: "network error"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		return Probe{OK: true}
	}
	return Probe{Gone: resp.StatusCode == 404, Detail: fmt.Sprintf("HTTP %d", resp.StatusCode)}
}

// ProbeVoice opens a realtime session for the model.
func (c *Client) ProbeVoice(ctx context.Context, key, model string) Probe {
	base := c.RealtimeBase
	if base == "" {
		base = "wss://api.openai.com/v1/realtime"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, base+"?model="+model, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + key}}})
	if err != nil {
		gone := resp != nil && resp.StatusCode == 404
		return Probe{Gone: gone, Detail: "connect failed"}
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	_, data, err := conn.Read(ctx)
	if err != nil {
		return Probe{Detail: "no response"}
	}
	var ev struct {
		Type  string `json:"type"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &ev)
	if ev.Type == "session.created" || ev.Type == "session.updated" {
		return Probe{OK: true}
	}
	code := ev.Error.Code
	if code == "" {
		code = ev.Type
	}
	return Probe{Gone: code == "model_not_found", Detail: code}
}

var (
	versionedRe   = regexp.MustCompile(`^(gpt(?:-[a-z]+)*)-(\d+(?:\.\d+)?)((?:-[a-z]+)*)$`)
	unversionedRe = regexp.MustCompile(`^gpt(?:-[a-z]+)+$`)
)

type family struct {
	prefix, suffix string
	version        []int
}

func parseFamily(m string) *family {
	if g := versionedRe.FindStringSubmatch(m); g != nil {
		var v []int
		for _, p := range strings.Split(g[2], ".") {
			n, _ := strconv.Atoi(p)
			v = append(v, n)
		}
		return &family{g[1], g[3], v}
	}
	if unversionedRe.MatchString(m) {
		return &family{m, "", []int{0}}
	}
	return nil
}

func cmpVer(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// NewerModels lists same-family newer models, newest first.
func NewerModels(model string, available map[string]*time.Time, usableUntil time.Time) []string {
	f := parseFamily(model)
	if f == nil {
		return nil
	}
	type cand struct {
		v    []int
		name string
	}
	var found []cand
	for name, sd := range available {
		o := parseFamily(name)
		if o == nil || o.prefix != f.prefix || o.suffix != f.suffix || cmpVer(o.version, f.version) <= 0 {
			continue
		}
		if sd == nil || sd.After(usableUntil) {
			found = append(found, cand{o.version, name})
		}
	}
	sort.Slice(found, func(i, j int) bool { return cmpVer(found[i].v, found[j].v) > 0 })
	var out []string
	for _, c := range found {
		out = append(out, c.name)
	}
	return out
}

// Notice is an alert.
type Notice struct {
	Key        string
	Text       string
	Problem    bool
	RepeatDays int // -1 = only once
}

// Result is the outcome of a check.
type Result struct {
	Notices      []Notice
	Replacements map[string]string
	Healthy      []string
}

type use struct {
	label, setting, model, key string
	probe                      func(ctx context.Context, model string) Probe
}

func checkUse(ctx context.Context, c *Client, u use, today time.Time, warnDays int, autoReplace bool, previous string) Result {
	res := Result{Replacements: map[string]string{}}
	available, err := c.ListModels(ctx, u.key)
	if err != nil {
		available = map[string]*time.Time{}
	}
	shutdown := available[u.model]
	newer := NewerModels(u.model, available, today.AddDate(0, 0, warnDays))
	cur := u.probe(ctx, u.model)
	if !cur.OK && !cur.Gone {
		time.Sleep(0) // retry once on transient failure
		cur = u.probe(ctx, u.model)
	}
	switchLead := shutdown != nil && !shutdown.After(today.AddDate(0, 0, 1))
	if cur.Gone || switchLead {
		var candidates []string
		for _, n := range newer {
			if n == previous {
				candidates = append([]string{n}, candidates...)
			} else {
				candidates = append(candidates, n)
			}
		}
		if autoReplace {
			for _, cand := range candidates {
				if u.probe(ctx, cand).OK {
					res.Replacements[u.model] = cand
					res.Notices = append(res.Notices, Notice{fmt.Sprintf("replaced:%s:%s", u.model, cand),
						fmt.Sprintf("%s: %s is no longer available. The receptionist switched itself to %s, which passed a live test. Make a test call, then set %s to %s in the business config.", u.label, u.model, cand, u.setting, cand), true, 7})
					return res
				}
			}
			if len(available) == 0 && previous != "" {
				res.Replacements[u.model] = previous
			}
		}
		text := fmt.Sprintf("%s: %s is no longer available and was not replaced automatically. Set %s to a current model now.", u.label, u.model, u.setting)
		if len(candidates) > 0 {
			text += " Candidates: " + strings.Join(candidates, ", ") + "."
		}
		res.Notices = append(res.Notices, Notice{"retired:" + u.model, text, true, 1})
		return res
	}
	if !cur.OK {
		res.Notices = append(res.Notices, Notice{"failing:" + u.model,
			fmt.Sprintf("%s: a live test of %s failed (%s). The model has not been retired, so check the API key, billing, %s, and OpenAI's status page.", u.label, u.model, cur.Detail, u.setting), true, 1})
		return res
	}
	if shutdown != nil && !shutdown.After(today.AddDate(0, 0, warnDays)) {
		days := int(shutdown.Sub(today).Hours() / 24)
		text := fmt.Sprintf("%s: OpenAI shuts down %s on %s (%d days). ", u.label, u.model, shutdown.Format("2006-01-02"), days)
		if len(newer) > 0 {
			text += "Newest replacement: " + newer[0] + "."
		} else {
			text += "No newer version found; pick one."
		}
		rep := 7
		if days <= 14 {
			rep = 1
		}
		res.Notices = append(res.Notices, Notice{"retiring:" + u.model, text, true, rep})
	} else if len(newer) > 0 {
		res.Notices = append(res.Notices, Notice{fmt.Sprintf("newer:%s:%s", u.model, newer[0]),
			fmt.Sprintf("%s: %s is available. You are on %s, which still works. Try the new one on a test call before switching.", u.label, newer[0], u.model), false, -1})
	}
	res.Healthy = append(res.Healthy, fmt.Sprintf("%s: %s passed a live test.", u.label, u.model))
	return res
}

func due(n Notice, sent map[string]string, today time.Time) bool {
	last, ok := sent[n.Key]
	if !ok {
		return true
	}
	if n.RepeatDays < 0 {
		return false
	}
	t, err := time.Parse("2006-01-02", last)
	if err != nil {
		return true
	}
	return !today.Before(t.AddDate(0, 0, n.RepeatDays))
}

// Options configure a run.
type Options struct {
	Client     *Client
	StatusPath string
	Today      time.Time
	Sender     email.Sender // nil = no email
	Getenv     func(string) string
}

// Run checks one business config.
func Run(ctx context.Context, cfg *config.BusinessConfig, o Options) (Result, error) {
	if o.StatusPath == "" {
		o.StatusPath = StatusPath
	}
	if o.Today.IsZero() {
		o.Today = time.Now().UTC()
	}
	today := time.Date(o.Today.Year(), o.Today.Month(), o.Today.Day(), 0, 0, 0, 0, time.UTC)
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Client == nil {
		o.Client = &Client{}
	}
	st := readStatus(o.StatusPath)
	voiceKey := o.Getenv("OPENAI_API_KEY")
	if a := cfg.Voice.Auth; a != nil {
		switch a.Type {
		case "api_key":
			if a.Env != "" {
				voiceKey = o.Getenv(a.Env)
			}
		case "oauth_static":
			if a.Token != "" {
				voiceKey = a.Token
			} else {
				voiceKey = o.Getenv(a.TokenEnv)
			}
		}
	}
	c := o.Client
	uses := []use{{"Phone voice", "voice.model", cfg.Voice.Model, voiceKey, func(ctx context.Context, m string) Probe { return c.ProbeVoice(ctx, voiceKey, m) }}}
	if cfg.Email != nil && cfg.Email.Summary.IsEnabled() && cfg.Email.Triggers.OnCallEnd {
		sk := o.Getenv(cfg.Email.Summary.APIKeyEnv)
		sm := cfg.Email.Summary.Model
		effort := ""
		if cfg.Email.Summary.ReasoningEffort != nil {
			effort = *cfg.Email.Summary.ReasoningEffort
		}
		uses = append(uses, use{"Call summary", "email.summary.model", sm, sk, func(ctx context.Context, m string) Probe { return c.ProbeSummary(ctx, sk, m, effort) }})
	}
	total := Result{Replacements: map[string]string{}}
	replacements := map[string]string{}
	for k, v := range st.Replacements {
		replacements[k] = v
	}
	for _, u := range uses {
		r := checkUse(ctx, c, u, today, cfg.ModelCheck.WarnDays, cfg.ModelCheck.AutoReplaceEnabled(), replacements[u.model])
		total.Notices = append(total.Notices, r.Notices...)
		total.Healthy = append(total.Healthy, r.Healthy...)
		delete(replacements, u.model)
		for k, v := range r.Replacements {
			total.Replacements[k] = v
		}
	}
	for k, v := range total.Replacements {
		replacements[k] = v
	}
	st.Replacements = replacements
	st.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	if err := writeStatus(o.StatusPath, st); err != nil {
		return total, err
	}
	if len(cfg.ModelCheck.AlertTo) == 0 || o.Sender == nil || cfg.Email == nil {
		return total, nil
	}
	var dueN []Notice
	for _, n := range total.Notices {
		if due(n, st.Sent, today) {
			dueN = append(dueN, n)
		}
	}
	hb := Notice{Key: "heartbeat:" + cfg.Business.Name, RepeatDays: 30}
	if len(dueN) == 0 && !due(hb, st.Sent, today) {
		return total, nil
	}
	problem, any := false, len(dueN) > 0
	for _, n := range dueN {
		if n.Problem {
			problem = true
		}
	}
	subject := fmt.Sprintf("AI receptionist model check: all OK [%s]", cfg.Business.Name)
	if problem {
		subject = fmt.Sprintf("ACTION NEEDED: AI receptionist model check [%s]", cfg.Business.Name)
	} else if any {
		subject = fmt.Sprintf("Newer AI model available [%s]", cfg.Business.Name)
	}
	var lines []string
	for _, n := range dueN {
		lines = append(lines, n.Text)
	}
	lines = append(lines, total.Healthy...)
	lines = append(lines, "This check runs daily and emails only when something changes, plus an all-OK note every 30 days. If those notes stop, the check has stopped.")
	if err := o.Sender.Send(ctx, email.Message{From: cfg.Email.From, To: cfg.ModelCheck.AlertTo, Subject: subject, Text: strings.Join(lines, "\n\n")}); err != nil {
		return total, err
	}
	for _, n := range append(dueN, hb) {
		st.Sent[n.Key] = today.Format("2006-01-02")
	}
	return total, writeStatus(o.StatusPath, st)
}
