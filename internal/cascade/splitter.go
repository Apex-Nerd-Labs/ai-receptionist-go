// Package cascade implements a cascaded STT -> LLM -> TTS voice pipeline
// that adapts any text-only llm.Provider to the realtime.Dialer / realtime.Session
// interface used by internal/session.
package cascade

import "strings"

// SentenceSplitter buffers streamed LLM tokens and emits complete sentences
// so TTS can begin synthesizing while the model is still generating.
type SentenceSplitter struct {
	buf      strings.Builder
	maxChunk int
}

// NewSentenceSplitter creates a splitter with an optional soft maximum chunk
// size (defaults to 180 runes when <= 0).
func NewSentenceSplitter(maxChunk int) *SentenceSplitter {
	if maxChunk <= 0 {
		maxChunk = 180
	}
	return &SentenceSplitter{maxChunk: maxChunk}
}

// Push appends a streamed token delta and returns zero or more ready sentences.
func (s *SentenceSplitter) Push(delta string) []string {
	if delta == "" {
		return nil
	}
	s.buf.WriteString(delta)
	var out []string
	for {
		cur := s.buf.String()
		cut := findSentenceBreak(cur, s.maxChunk)
		if cut < 0 {
			break
		}
		piece := strings.TrimSpace(cur[:cut])
		rest := strings.TrimLeft(cur[cut:], " \t\r\n")
		s.buf.Reset()
		s.buf.WriteString(rest)
		if piece != "" {
			out = append(out, piece)
		}
	}
	return out
}

// Flush drains any remaining buffered text at the end of a response.
func (s *SentenceSplitter) Flush() string {
	piece := strings.TrimSpace(s.buf.String())
	s.buf.Reset()
	return piece
}

func findSentenceBreak(s string, maxChunk int) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' {
			return i + 1
		}
		if (c == '.' || c == '!' || c == '?') && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\n' || s[i+1] == '\t') {
			return i + 1
		}
	}
	if len(s) >= maxChunk {
		if idx := strings.LastIndexAny(s[:maxChunk], ",; "); idx > maxChunk/3 {
			return idx + 1
		}
		return maxChunk
	}
	return -1
}
