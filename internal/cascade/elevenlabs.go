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
	"time"

	"github.com/coder/websocket"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
)

const (
	defaultElevenLabsBaseURL = "wss://api.elevenlabs.io"
	defaultElevenLabsModel   = "eleven_flash_v2_5"
)

// ElevenLabsConfig configures the ElevenLabs WebSocket stream-input TTS client
// (https://elevenlabs.io/docs/developers/websockets).
type ElevenLabsConfig struct {
	BaseURL    string
	Model      string
	VoiceID    string
	SampleRate int
	APIKey     string
	APIKeyEnv  string
	APIKeyFile string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// ElevenLabsTTS implements TTS over ElevenLabs /v1/text-to-speech/{voice_id}/stream-input.
type ElevenLabsTTS struct {
	baseURL      string
	model        string
	defaultVoice string
	sampleRate   int
	apiKey       string
	timeout      time.Duration
	httpClient   *http.Client
}

// NewElevenLabsTTS constructs an ElevenLabs streaming TTS client.
func NewElevenLabsTTS(cfg ElevenLabsConfig) (*ElevenLabsTTS, error) {
	key, err := resolveSpeechAPIKey(cfg.APIKey, cfg.APIKeyFile, cfg.APIKeyEnv, "ELEVENLABS_API_KEY")
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultElevenLabsBaseURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultElevenLabsModel
	}
	sr := cfg.SampleRate
	if sr <= 0 {
		sr = sampleRate24k
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &ElevenLabsTTS{
		baseURL:      base,
		model:        model,
		defaultVoice: strings.TrimSpace(cfg.VoiceID),
		sampleRate:   sr,
		apiKey:       key,
		timeout:      timeout,
		httpClient:   cfg.HTTPClient,
	}, nil
}

func (e *ElevenLabsTTS) streamURL(voice string) (string, error) {
	if voice == "" {
		return "", fmt.Errorf("elevenlabs tts: voice_id is required")
	}
	base := e.baseURL
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("elevenlabs base_url: %w", err)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/text-to-speech/" + url.PathEscape(voice) + "/stream-input"
	q := u.Query()
	q.Set("model_id", e.model)
	q.Set("output_format", fmt.Sprintf("pcm_%d", e.sampleRate))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type elevenLabsResp struct {
	Audio   string `json:"audio"`
	IsFinal bool   `json:"isFinal"`
	Error   string `json:"error"`
	Message string `json:"message"`
}

// Synthesize streams PCM16 audio for text from ElevenLabs over WebSocket.
// Cancelling ctx immediately closes the WebSocket and stops emitting audio
// (barge-in).
func (e *ElevenLabsTTS) Synthesize(ctx context.Context, text, voice string, emit func(pcm24k []byte) error) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if strings.TrimSpace(voice) == "" {
		voice = e.defaultVoice
	}
	wsURL, err := e.streamURL(strings.TrimSpace(voice))
	if err != nil {
		return err
	}

	sctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	hdr := http.Header{}
	if e.apiKey != "" {
		hdr.Set("xi-api-key", e.apiKey)
	}
	conn, resp, err := websocket.Dial(sctx, wsURL, &websocket.DialOptions{
		HTTPHeader: hdr,
		HTTPClient: e.httpClient,
	})
	if err != nil {
		status := ""
		if resp != nil {
			status = fmt.Sprintf(" (HTTP %d)", resp.StatusCode)
		}
		return fmt.Errorf("elevenlabs dial%s: %w", status, llm.RedactError(err, e.apiKey))
	}
	// Allow larger base64 audio frames.
	conn.SetReadLimit(4 * 1024 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "done")

	// 1. BOS (beginning of stream)
	bos, _ := json.Marshal(map[string]any{
		"text": " ",
		"voice_settings": map[string]any{
			"stability":        0.5,
			"similarity_boost": 0.75,
		},
	})
	if err := conn.Write(sctx, websocket.MessageText, bos); err != nil {
		return llm.RedactError(err, e.apiKey)
	}
	// 2. Text chunk
	chunkMsg, _ := json.Marshal(map[string]any{
		"text":                   text + " ",
		"try_trigger_generation": true,
	})
	if err := conn.Write(sctx, websocket.MessageText, chunkMsg); err != nil {
		return llm.RedactError(err, e.apiKey)
	}
	// 3. EOS (end of stream)
	if err := conn.Write(sctx, websocket.MessageText, []byte(`{"text":""}`)); err != nil {
		return llm.RedactError(err, e.apiKey)
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_, data, err := conn.Read(sctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) && (closeErr.Code == websocket.StatusNormalClosure || closeErr.Code == websocket.StatusGoingAway) {
				return nil
			}
			if strings.Contains(err.Error(), "EOF") {
				return nil
			}
			return llm.RedactError(err, e.apiKey)
		}
		var msg elevenLabsResp
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.Error != "" {
			detail := msg.Error
			if msg.Message != "" {
				detail += ": " + msg.Message
			}
			return fmt.Errorf("elevenlabs tts: %s", llm.Redact(detail, e.apiKey))
		}
		if msg.Audio != "" {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pcm, err := base64.StdEncoding.DecodeString(msg.Audio)
			if err != nil {
				return fmt.Errorf("elevenlabs decode audio: %w", err)
			}
			if e.sampleRate != sampleRate24k {
				pcm = ResamplePCM16(pcm, e.sampleRate, sampleRate24k)
			}
			if len(pcm) > 0 {
				if err := emit(pcm); err != nil {
					return err
				}
			}
		}
		if msg.IsFinal {
			return nil
		}
	}
}
