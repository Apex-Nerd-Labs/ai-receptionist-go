package cascade

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
)

const (
	defaultCartesiaBaseURL    = "wss://api.cartesia.ai"
	defaultCartesiaModel      = "sonic-3.6"
	defaultCartesiaAPIVersion = "2026-08-14"
)

// CartesiaConfig configures the Cartesia Sonic WebSocket TTS client
// (https://docs.cartesia.ai/api-reference/tts/websocket).
type CartesiaConfig struct {
	BaseURL    string
	Model      string
	VoiceID    string
	Language   string
	SampleRate int
	APIVersion string
	APIKey     string
	APIKeyEnv  string
	APIKeyFile string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// CartesiaTTS implements TTS over Cartesia /tts/websocket.
type CartesiaTTS struct {
	baseURL      string
	model        string
	defaultVoice string
	language     string
	sampleRate   int
	apiVersion   string
	apiKey       string
	timeout      time.Duration
	httpClient   *http.Client
	ctxSeq       atomic.Uint64
}

// NewCartesiaTTS constructs a Cartesia Sonic streaming TTS client.
func NewCartesiaTTS(cfg CartesiaConfig) (*CartesiaTTS, error) {
	key, err := resolveSpeechAPIKey(cfg.APIKey, cfg.APIKeyFile, cfg.APIKeyEnv, "CARTESIA_API_KEY")
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultCartesiaBaseURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultCartesiaModel
	}
	sr := cfg.SampleRate
	if sr <= 0 {
		sr = sampleRate24k
	}
	apiVer := strings.TrimSpace(cfg.APIVersion)
	if apiVer == "" {
		apiVer = defaultCartesiaAPIVersion
	}
	lang := strings.TrimSpace(cfg.Language)
	if lang == "" {
		lang = "en"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &CartesiaTTS{
		baseURL:      base,
		model:        model,
		defaultVoice: strings.TrimSpace(cfg.VoiceID),
		language:     lang,
		sampleRate:   sr,
		apiVersion:   apiVer,
		apiKey:       key,
		timeout:      timeout,
		httpClient:   cfg.HTTPClient,
	}, nil
}

func (c *CartesiaTTS) wsURL() (string, error) {
	base := c.baseURL
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("cartesia base_url: %w", err)
	}
	if !strings.HasSuffix(u.Path, "/tts/websocket") {
		u.Path = strings.TrimRight(u.Path, "/") + "/tts/websocket"
	}
	return u.String(), nil
}

type cartesiaResp struct {
	Type       string `json:"type"`
	Data       string `json:"data"`
	Done       bool   `json:"done"`
	Error      string `json:"error"`
	StatusCode int    `json:"status_code"`
	ContextID  string `json:"context_id"`
}

// Synthesize streams PCM16 audio for text from Cartesia Sonic over WebSocket.
// Cancelling ctx sends a best-effort cancel frame for the active context_id,
// closes the WebSocket, and stops emitting audio immediately.
func (c *CartesiaTTS) Synthesize(ctx context.Context, text, voice string, emit func(pcm24k []byte) error) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if strings.TrimSpace(voice) == "" {
		voice = c.defaultVoice
	}
	voice = strings.TrimSpace(voice)
	if voice == "" {
		return fmt.Errorf("cartesia tts: voice_id is required")
	}
	wsURL, err := c.wsURL()
	if err != nil {
		return err
	}

	sctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	hdr := http.Header{}
	hdr.Set("Cartesia-Version", c.apiVersion)
	if c.apiKey != "" {
		hdr.Set("X-API-Key", c.apiKey)
	}
	conn, resp, err := websocket.Dial(sctx, wsURL, &websocket.DialOptions{
		HTTPHeader: hdr,
		HTTPClient: c.httpClient,
	})
	if err != nil {
		status := ""
		if resp != nil {
			status = fmt.Sprintf(" (HTTP %d)", resp.StatusCode)
		}
		return fmt.Errorf("cartesia dial%s: %w", status, llm.RedactError(err, c.apiKey))
	}
	conn.SetReadLimit(4 * 1024 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "done")

	contextID := fmt.Sprintf("ctx-%d-%d", time.Now().UnixNano(), c.ctxSeq.Add(1))
	reqPayload, err := json.Marshal(map[string]any{
		"model_id":   c.model,
		"transcript": text,
		"voice": map[string]any{
			"mode": "id",
			"id":   voice,
		},
		"language":   c.language,
		"context_id": contextID,
		"output_format": map[string]any{
			"container":   "raw",
			"encoding":    "pcm_s16le",
			"sample_rate": c.sampleRate,
		},
		"continue": false,
	})
	if err != nil {
		return err
	}
	if err := conn.Write(sctx, websocket.MessageText, reqPayload); err != nil {
		return llm.RedactError(err, c.apiKey)
	}

	sendCancel := func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer ccancel()
		payload, _ := json.Marshal(map[string]any{
			"context_id": contextID,
			"cancel":     true,
		})
		_ = conn.Write(cctx, websocket.MessageText, payload)
	}

	for {
		if ctx.Err() != nil {
			sendCancel()
			return ctx.Err()
		}
		_, data, err := conn.Read(sctx)
		if err != nil {
			if ctx.Err() != nil {
				sendCancel()
				return ctx.Err()
			}
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) && (closeErr.Code == websocket.StatusNormalClosure || closeErr.Code == websocket.StatusGoingAway) {
				return nil
			}
			if strings.Contains(err.Error(), "EOF") {
				return nil
			}
			return llm.RedactError(err, c.apiKey)
		}
		var msg cartesiaResp
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.Type == "error" || msg.Error != "" {
			return fmt.Errorf("cartesia tts (status %d): %s", msg.StatusCode, llm.Redact(msg.Error, c.apiKey))
		}
		if msg.Type == "chunk" && msg.Data != "" {
			if ctx.Err() != nil {
				sendCancel()
				return ctx.Err()
			}
			pcm, err := base64.StdEncoding.DecodeString(msg.Data)
			if err != nil {
				return fmt.Errorf("cartesia decode audio: %w", err)
			}
			if c.sampleRate != sampleRate24k {
				pcm = ResamplePCM16(pcm, c.sampleRate, sampleRate24k)
			}
			if len(pcm) > 0 {
				if err := emit(pcm); err != nil {
					return err
				}
			}
		}
		if msg.Type == "done" || msg.Done {
			return nil
		}
	}
}
