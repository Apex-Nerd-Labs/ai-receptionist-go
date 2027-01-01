package llm

import (
	"context"
	"fmt"
	"strings"
)

// Summarizer adapts any llm.Provider to summarize call transcripts,
// implementing internal/email.Summarizer.
type Summarizer struct {
	Provider Provider
	MaxChars int
}

// NewSummarizer returns a Summarizer backed by p.
func NewSummarizer(p Provider) *Summarizer {
	return &Summarizer{Provider: p, MaxChars: 16000}
}

// Summarize produces a concise 2-3 sentence summary of a phone call transcript.
// Returns "" on error (matching OpenAISummarizer).
func (s *Summarizer) Summarize(ctx context.Context, businessName, transcript string) string {
	if s.Provider == nil || strings.TrimSpace(transcript) == "" {
		return ""
	}
	if s.MaxChars > 0 && len(transcript) > s.MaxChars {
		transcript = transcript[:s.MaxChars]
	}
	resp, err := s.Provider.Complete(ctx, Request{
		System: fmt.Sprintf("Summarize this phone call transcript for %s in 2-3 concise sentences. Include who called, what they needed, and what action was taken.", businessName),
		Messages: []Message{
			{Role: RoleUser, Content: transcript},
		},
		MaxTokens: 200,
	})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(resp.Content)
}
