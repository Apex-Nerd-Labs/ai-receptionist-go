// Package transcript captures and writes call transcripts.
package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/callmeta"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// Segment is one transcript entry.
type Segment struct {
	Role          string `json:"role"` // caller, agent, tool
	Text          string `json:"text"`
	Timestamp     string `json:"timestamp"`
	Language      string `json:"language,omitempty"`
	ToolArguments string `json:"tool_arguments,omitempty"`
	ToolOutput    string `json:"tool_output,omitempty"`
}

// Capture collects segments during a call.
type Capture struct {
	mu       sync.Mutex
	segments []Segment
}

// Add appends a segment with the current time.
func (c *Capture) Add(s Segment) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Timestamp == "" {
		s.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	c.segments = append(c.segments, s)
}

// Segments returns a copy.
func (c *Capture) Segments() []Segment {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Segment(nil), c.segments...)
}

// ToJSON renders the JSON transcript.
func ToJSON(segs []Segment, md *callmeta.CallMetadata) ([]byte, error) {
	if segs == nil {
		segs = []Segment{}
	}
	return json.MarshalIndent(map[string]any{"metadata": md, "segments": segs}, "", "  ")
}

func d(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ToMarkdown renders the Markdown transcript.
func ToMarkdown(segs []Segment, md *callmeta.CallMetadata) string {
	var l []string
	l = append(l, "# Call transcript — "+md.BusinessName, "")
	l = append(l, "- Call ID: `"+md.CallID+"`")
	caller := md.Phone()
	if caller == "" {
		caller = "Unknown"
	}
	l = append(l, "- Caller: "+caller, "- Start: "+md.StartTS)
	if md.EndTS != nil {
		l = append(l, "- End: "+*md.EndTS)
	}
	if md.DurationSeconds != nil {
		l = append(l, fmt.Sprintf("- Duration: %ds", int(*md.DurationSeconds)))
	}
	if len(md.Outcomes) > 0 {
		l = append(l, "- Outcomes: "+strings.Join(md.Outcomes, ", "))
	}
	if md.TransferTarget != nil {
		l = append(l, "- Transferred to: "+*md.TransferTarget)
	}
	if md.AgentEndReason != nil {
		l = append(l, "- Agent end reason: "+*md.AgentEndReason)
	}
	if md.AppointmentDetails != nil {
		l = append(l, "- Appointment: "+md.AppointmentDetails.StartISO)
	}
	if md.RecordingFailed {
		l = append(l, "- Recording: failed")
	} else if md.RecordingArtifact != nil {
		l = append(l, "- Recording: "+d(md.RecordingArtifact))
	}
	if len(md.LanguagesDetected) > 0 {
		l = append(l, "- Languages: "+strings.Join(md.LanguagesDetected, ", "))
	}
	if len(md.FAQsAnswered) > 0 {
		l = append(l, "- FAQs answered: "+strings.Join(md.FAQsAnswered, ", "))
	}
	l = append(l, "", "---", "")
	for _, s := range segs {
		switch s.Role {
		case "caller":
			lang := ""
			if s.Language != "" {
				lang = " _(" + s.Language + ")_"
			}
			l = append(l, "**Caller:**"+lang+" "+s.Text)
		case "agent":
			l = append(l, "**Agent:** "+s.Text)
		case "tool":
			l = append(l, "**Tool:** "+s.Text)
			if s.ToolArguments != "" {
				l = append(l, "  - arguments: `"+s.ToolArguments+"`")
			}
			if s.ToolOutput != "" {
				l = append(l, "  - output: "+s.ToolOutput)
			}
		}
		l = append(l, "")
	}
	return strings.Join(l, "\n")
}

// WriteResult holds written paths.
type WriteResult struct {
	JSONPath     string
	MarkdownPath string
}

var unsafeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// Write writes enabled transcript formats.
func Write(cfg *config.TranscriptsConfig, md *callmeta.CallMetadata, segs []Segment) WriteResult {
	var res WriteResult
	if cfg == nil || !cfg.Enabled {
		return res
	}
	dir := cfg.Storage.Path
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res
	}
	id := md.CallID
	if id == "" {
		id = "unknown"
	}
	stem := "transcript_" + time.Now().UTC().Format("20060102_150405") + "_" + unsafeRe.ReplaceAllString(id, "-")
	for _, f := range cfg.Formats {
		switch f {
		case "json":
			p := filepath.Join(dir, stem+".json")
			if b, err := ToJSON(segs, md); err == nil && os.WriteFile(p, b, 0o644) == nil {
				res.JSONPath = p
			}
		case "markdown":
			p := filepath.Join(dir, stem+".md")
			if os.WriteFile(p, []byte(ToMarkdown(segs, md)), 0o644) == nil {
				res.MarkdownPath = p
			}
		}
	}
	return res
}

// PlainText renders a plain text transcript for email attachment.
func PlainText(segs []Segment) string {
	var b strings.Builder
	for _, s := range segs {
		switch s.Role {
		case "caller":
			fmt.Fprintf(&b, "Caller: %s\n", s.Text)
		case "agent":
			fmt.Fprintf(&b, "Agent: %s\n", s.Text)
		case "tool":
			fmt.Fprintf(&b, "[tool %s] %s\n", s.Text, s.ToolOutput)
		}
	}
	return b.String()
}
