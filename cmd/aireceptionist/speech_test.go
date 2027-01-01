package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/cascade"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestResolveSpeechConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	appCfg := filepath.Join(dir, "aireceptionist.yaml")
	if err := os.WriteFile(appCfg, []byte(`llm:
  stt:
    provider: openai
    model: whisper-app
  tts:
    provider: openai
    voice: app-voice
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAppConfig(appCfg); err != nil {
		t.Fatalf("loadAppConfig: %v", err)
	}
	defer func() { _ = loadAppConfig("") }()

	bcfg := &config.BusinessConfig{
		LLM: &config.LLMConfig{
			STT: &config.SpeechEndpointConfig{Provider: "deepgram", Model: "nova-3"},
			TTS: &config.SpeechEndpointConfig{Provider: "cartesia", Voice: "biz-voice"},
		},
	}

	gotSTT, err := resolveSTTConfig(nil, bcfg)
	if err != nil || gotSTT.Provider != "deepgram" || gotSTT.Model != "nova-3" {
		t.Fatalf("resolveSTTConfig = %+v, err=%v", gotSTT, err)
	}
	gotTTS, err := resolveTTSConfig(nil, bcfg)
	if err != nil || gotTTS.Provider != "cartesia" || gotTTS.Voice != "biz-voice" {
		t.Fatalf("resolveTTSConfig = %+v, err=%v", gotTTS, err)
	}

	t.Setenv("AIRECEPTIONIST_STT_MODEL", "nova-env")
	t.Setenv("AIRECEPTIONIST_TTS_PROVIDER", "elevenlabs")
	gotSTT, _ = resolveSTTConfig(nil, bcfg)
	gotTTS, _ = resolveTTSConfig(nil, bcfg)
	if gotSTT.Model != "nova-env" || gotTTS.Provider != "elevenlabs" {
		t.Errorf("env override failed: stt=%+v tts=%+v", gotSTT, gotTTS)
	}

	sttCmd := newSTTCmd()
	subSTT, _, _ := sttCmd.Find([]string{"test"})
	_ = subSTT.Flags().Set("model", "nova-flag")
	gotSTT, _ = resolveSTTConfig(subSTT.Flags(), bcfg)
	if gotSTT.Model != "nova-flag" {
		t.Errorf("flag override failed: %+v", gotSTT)
	}
}

func TestSTTTestCommandDeepgram(t *testing.T) {
	secret := "dg-cli-secret-do-not-print"
	t.Setenv("TEST_DG_KEY", secret)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx := r.Context()
		for {
			mt, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if mt == websocket.MessageText && strings.Contains(string(data), "Finalize") {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"Results","is_final":true,"speech_final":true,"channel":{"alternatives":[{"transcript":"test audio ok"}]}}`))
				return
			}
		}
	}))
	defer srv.Close()

	inWAV := filepath.Join(t.TempDir(), "in.wav")
	if err := os.WriteFile(inWAV, cascade.WrapWAV24kMono(make([]byte, 4800)), 0o600); err != nil {
		t.Fatal(err)
	}

	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"stt", "test",
		"--provider", "deepgram",
		"--base-url", srv.URL,
		"--model", "nova-3",
		"--api-key-env", "TEST_DG_KEY",
		"--file", inWAV,
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute failed: %v (stderr=%s)", err, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Transcript: test audio ok") || !strings.Contains(out, "TTFT:") {
		t.Errorf("unexpected stdout:\n%s", out)
	}
	if strings.Contains(out, secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("API key leaked in stt test output")
	}
}

func TestTTSTestCommandElevenLabsAndCartesia(t *testing.T) {
	elSecret := "el-cli-secret-do-not-print"
	ctSecret := "ct-cli-secret-do-not-print"
	t.Setenv("TEST_EL_KEY", elSecret)
	t.Setenv("TEST_CT_KEY", ctSecret)

	pcm := make([]byte, 2400)
	pcm[0] = 7

	elSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		for i := 0; i < 3; i++ {
			_, _, _ = conn.Read(r.Context())
		}
		msg, _ := json.Marshal(map[string]any{"audio": base64.StdEncoding.EncodeToString(pcm), "isFinal": true})
		_ = conn.Write(r.Context(), websocket.MessageText, msg)
	}))
	defer elSrv.Close()

	ctSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		_, data, _ := conn.Read(r.Context())
		var req map[string]any
		_ = json.Unmarshal(data, &req)
		ctxID, _ := req["context_id"].(string)
		m1, _ := json.Marshal(map[string]any{"type": "chunk", "data": base64.StdEncoding.EncodeToString(pcm), "done": false, "context_id": ctxID})
		m2, _ := json.Marshal(map[string]any{"type": "done", "done": true, "context_id": ctxID})
		_ = conn.Write(r.Context(), websocket.MessageText, m1)
		_ = conn.Write(r.Context(), websocket.MessageText, m2)
	}))
	defer ctSrv.Close()

	elOut := filepath.Join(t.TempDir(), "el.wav")
	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"tts", "test",
		"--provider", "elevenlabs",
		"--base-url", elSrv.URL,
		"--voice", "voice_abc",
		"--api-key-env", "TEST_EL_KEY",
		"--text", "Hello world",
		"--out", elOut,
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("elevenlabs tts test failed: %v (stderr=%s)", err, stderr.String())
	}
	raw, err := os.ReadFile(elOut)
	if err != nil || len(raw) != 44+len(pcm) || string(raw[:4]) != "RIFF" {
		t.Fatalf("invalid elevenlabs WAV: len=%d err=%v", len(raw), err)
	}
	if !strings.Contains(stdout.String(), "TTFB:") || strings.Contains(stdout.String(), elSecret) {
		t.Errorf("unexpected elevenlabs output:\n%s", stdout.String())
	}

	ctOut := filepath.Join(t.TempDir(), "ct.wav")
	root2 := newRootCmd()
	var stdout2, stderr2 bytes.Buffer
	root2.SetOut(&stdout2)
	root2.SetErr(&stderr2)
	root2.SetArgs([]string{
		"tts", "test",
		"--provider", "cartesia",
		"--base-url", ctSrv.URL,
		"--voice", "voice_uuid",
		"--api-key-env", "TEST_CT_KEY",
		"--text", "Hello world",
		"--out", ctOut,
	})
	if err := root2.Execute(); err != nil {
		t.Fatalf("cartesia tts test failed: %v (stderr=%s)", err, stderr2.String())
	}
	raw2, err := os.ReadFile(ctOut)
	if err != nil || len(raw2) != 44+len(pcm) || string(raw2[:4]) != "RIFF" {
		t.Fatalf("invalid cartesia WAV: len=%d err=%v", len(raw2), err)
	}
	if !strings.Contains(stdout2.String(), "TTFB:") || strings.Contains(stdout2.String(), ctSecret) {
		t.Errorf("unexpected cartesia output:\n%s", stdout2.String())
	}
}
