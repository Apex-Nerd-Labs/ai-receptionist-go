package cascade

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/llm"
)

const (
	defaultOpenAIBaseURL = "https://api.openai.com/v1"
	defaultSTTModel      = "whisper-1"
	defaultTTSModel      = "tts-1"
	defaultTTSVoice      = "alloy"
	sampleRate24k        = 24000
	ttsChunkBytes        = 4800 // 100ms of 24kHz 16-bit mono PCM
)

// STT transcribes a 24kHz 16-bit signed little-endian mono PCM utterance.
type STT interface {
	Transcribe(ctx context.Context, pcm24k []byte) (string, error)
}

// TTS synthesizes text into 24kHz 16-bit signed little-endian mono PCM chunks.
type TTS interface {
	Synthesize(ctx context.Context, text, voice string, emit func(pcm24k []byte) error) error
}

// SpeechConfig configures an OpenAI-compatible STT or TTS HTTP endpoint.
type SpeechConfig struct {
	BaseURL    string
	Model      string
	Voice      string
	APIKey     string
	APIKeyEnv  string
	APIKeyFile string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// OpenAISTT calls an OpenAI-compatible /audio/transcriptions endpoint.
type OpenAISTT struct {
	baseURL string
	model   string
	apiKey  string
	client  *http.Client
}

// NewOpenAISTT constructs an OpenAI-compatible STT client.
func NewOpenAISTT(cfg SpeechConfig) (*OpenAISTT, error) {
	key, err := llm.ResolveAPIKey(llm.Config{
		Provider:   llm.ProviderOpenAI,
		APIKey:     cfg.APIKey,
		APIKeyEnv:  cfg.APIKeyEnv,
		APIKeyFile: cfg.APIKeyFile,
	})
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultOpenAIBaseURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultSTTModel
	}
	client := cfg.HTTPClient
	if client == nil {
		t := cfg.Timeout
		if t <= 0 {
			t = 30 * time.Second
		}
		client = &http.Client{Timeout: t}
	}
	return &OpenAISTT{
		baseURL: base,
		model:   model,
		apiKey:  key,
		client:  client,
	}, nil
}

// Transcribe wraps pcm24k in a WAV container and POSTs to /audio/transcriptions.
func (s *OpenAISTT) Transcribe(ctx context.Context, pcm24k []byte) (string, error) {
	if len(pcm24k) == 0 {
		return "", nil
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("model", s.model); err != nil {
		return "", err
	}
	fw, err := mw.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wrapWAV24kMono(pcm24k)); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return "", llm.RedactError(err, s.apiKey)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("stt HTTP %d: %s", resp.StatusCode, llm.Redact(string(raw), s.apiKey))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("stt decode: %w", err)
	}
	return strings.TrimSpace(parsed.Text), nil
}

// OpenAITTS calls an OpenAI-compatible /audio/speech endpoint requesting raw
// 24kHz PCM16 output and streaming it into emit as chunks arrive.
type OpenAITTS struct {
	baseURL      string
	model        string
	defaultVoice string
	apiKey       string
	client       *http.Client
}

// NewOpenAITTS constructs an OpenAI-compatible TTS client.
func NewOpenAITTS(cfg SpeechConfig) (*OpenAITTS, error) {
	key, err := llm.ResolveAPIKey(llm.Config{
		Provider:   llm.ProviderOpenAI,
		APIKey:     cfg.APIKey,
		APIKeyEnv:  cfg.APIKeyEnv,
		APIKeyFile: cfg.APIKeyFile,
	})
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultOpenAIBaseURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultTTSModel
	}
	voice := strings.TrimSpace(cfg.Voice)
	if voice == "" {
		voice = defaultTTSVoice
	}
	client := cfg.HTTPClient
	if client == nil {
		t := cfg.Timeout
		if t <= 0 {
			t = 60 * time.Second
		}
		client = &http.Client{Timeout: t}
	}
	return &OpenAITTS{
		baseURL:      base,
		model:        model,
		defaultVoice: voice,
		apiKey:       key,
		client:       client,
	}, nil
}

// Synthesize streams 24kHz PCM16 audio for text from /audio/speech.
func (t *OpenAITTS) Synthesize(ctx context.Context, text, voice string, emit func(pcm24k []byte) error) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if strings.TrimSpace(voice) == "" {
		voice = t.defaultVoice
	}
	payload, err := json.Marshal(map[string]any{
		"model":           t.model,
		"input":           text,
		"voice":           voice,
		"response_format": "pcm",
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+"/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.apiKey)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return llm.RedactError(err, t.apiKey)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("tts HTTP %d: %s", resp.StatusCode, llm.Redact(string(raw), t.apiKey))
	}

	buf := make([]byte, ttsChunkBytes)
	var leftover byte
	hasLeftover := false
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := make([]byte, 0, n+1)
			if hasLeftover {
				chunk = append(chunk, leftover)
				hasLeftover = false
			}
			chunk = append(chunk, buf[:n]...)
			if len(chunk)%2 == 1 {
				leftover = chunk[len(chunk)-1]
				hasLeftover = true
				chunk = chunk[:len(chunk)-1]
			}
			if len(chunk) > 0 {
				if err := emit(chunk); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func wrapWAV24kMono(pcm []byte) []byte {
	const (
		channels      = 1
		bitsPerSample = 16
		byteRate      = sampleRate24k * channels * bitsPerSample / 8
		blockAlign    = channels * bitsPerSample / 8
	)
	dataLen := uint32(len(pcm))
	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], channels)
	binary.LittleEndian.PutUint32(out[24:28], sampleRate24k)
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], bitsPerSample)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], pcm)
	return out
}

func llmResolveKey(apiKey, apiKeyFile, apiKeyEnv string) (string, error) {
	return llm.ResolveAPIKey(llm.Config{
		APIKey:     apiKey,
		APIKeyFile: apiKeyFile,
		APIKeyEnv:  apiKeyEnv,
	})
}
