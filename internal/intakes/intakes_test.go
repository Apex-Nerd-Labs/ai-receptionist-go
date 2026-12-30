package intakes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistPartialThenFinal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "intakes")
	s := &Submission{CaseType: "example", BusinessName: "Acme", CallID: "call/../1", Status: "partial"}
	s.SetAnswer(Answer{QuestionKey: "name", SpokenText: "Jane"})
	s.SetAnswer(Answer{QuestionKey: "name", SpokenText: "Jane Doe"})
	if a := s.AnswerFor("name"); a == nil || a.SpokenText != "Jane Doe" {
		t.Fatalf("answer not replaced: %+v", a)
	}
	p, err := PersistPartial(s, dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(filepath.Base(p), "..") || strings.Contains(filepath.Base(p), "/") {
		t.Fatalf("unsafe path %s", p)
	}
	f, err := PersistFinal(s, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f, ".final.json") {
		t.Fatalf("final path %s", f)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("partial file should be removed after final, err=%v", err)
	}
}
