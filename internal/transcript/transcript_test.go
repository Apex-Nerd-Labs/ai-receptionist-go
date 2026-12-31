package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/callmeta"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestWriteFormats(t *testing.T) {
	dir := t.TempDir()
	c := &Capture{}
	c.Add(Segment{Role: "caller", Text: "Hello there"})
	c.Add(Segment{Role: "agent", Text: "Hi, how can I help?"})
	md := callmeta.New("call-1", "Acme", "+15551230000", time.Now())
	md.Finalize(time.Now())
	cfg := &config.TranscriptsConfig{Enabled: true, Storage: config.TranscriptStorageConfig{Type: "local", Path: dir}, Formats: []string{"json", "markdown"}}
	res := Write(cfg, md, c.Segments())
	if res.JSONPath == "" || res.MarkdownPath == "" {
		t.Fatalf("result %+v", res)
	}
	for _, p := range []string{res.JSONPath, res.MarkdownPath} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		if filepath.Dir(p) != filepath.Clean(dir) {
			t.Errorf("written outside dir: %s", p)
		}
	}
	b, _ := os.ReadFile(res.MarkdownPath)
	if !strings.Contains(string(b), "Hello there") {
		t.Errorf("markdown missing text: %s", b)
	}
	if !strings.Contains(PlainText(c.Segments()), "Caller: Hello there") {
		t.Errorf("plain text: %s", PlainText(c.Segments()))
	}
}
