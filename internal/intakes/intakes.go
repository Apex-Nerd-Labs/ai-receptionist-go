// Package intakes stores structured phone intake submissions, mirroring
// upstream receptionist/intakes.
package intakes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Answer is one answered intake question.
type Answer struct {
	QuestionKey    string `json:"question_key"`
	Prompt         string `json:"prompt"`
	SpokenText     string `json:"spoken_text"`
	Language       string `json:"language"`
	EnglishSummary string `json:"english_summary"`
	CapturedAt     string `json:"captured_at"`
}

// Submission is a partial or final intake.
type Submission struct {
	CaseType        string   `json:"case_type"`
	BusinessName    string   `json:"business_name"`
	CallID          string   `json:"call_id"`
	CallerName      string   `json:"caller_name"`
	CallbackNumber  string   `json:"callback_number"`
	Language        string   `json:"language"`
	EnglishOverview string   `json:"english_overview"`
	Status          string   `json:"status"`
	StartedAt       string   `json:"started_at"`
	CompletedAt     *string  `json:"completed_at"`
	Answers         []Answer `json:"answers"`
}

// Now returns a UTC ISO timestamp.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// AnswerFor returns the answer for a question key, or nil.
func (s *Submission) AnswerFor(key string) *Answer {
	for i := range s.Answers {
		if s.Answers[i].QuestionKey == key {
			return &s.Answers[i]
		}
	}
	return nil
}

// SetAnswer inserts or replaces an answer.
func (s *Submission) SetAnswer(a Answer) {
	if a.CapturedAt == "" {
		a.CapturedAt = Now()
	}
	if a.Language == "" {
		a.Language = "en"
	}
	for i := range s.Answers {
		if s.Answers[i].QuestionKey == a.QuestionKey {
			s.Answers[i] = a
			return
		}
	}
	s.Answers = append(s.Answers, a)
}

var unsafeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// SafeCallID sanitizes a call id for file names.
func SafeCallID(id string) string {
	s := unsafeRe.ReplaceAllString(id, "-")
	if s == "" {
		return "unknown"
	}
	return s
}

func partialPath(dir, callID string) string {
	return filepath.Join(dir, "intake_"+SafeCallID(callID)+".partial.json")
}

func finalPath(dir, callID string) string {
	return filepath.Join(dir, "intake_"+time.Now().UTC().Format("20060102_150405")+"_"+SafeCallID(callID)+".final.json")
}

func atomicWrite(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// PersistPartial writes the partial intake JSON.
func PersistPartial(s *Submission, dir string) (string, error) {
	p := partialPath(dir, s.CallID)
	return p, atomicWrite(p, s)
}

// PersistFinal writes the final intake JSON and removes the partial.
func PersistFinal(s *Submission, dir string) (string, error) {
	p := finalPath(dir, s.CallID)
	if err := atomicWrite(p, s); err != nil {
		return p, err
	}
	_ = os.Remove(partialPath(dir, s.CallID))
	return p, nil
}
