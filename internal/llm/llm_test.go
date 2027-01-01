package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenAICompleteAndHeaders(t *testing.T) {
	var gotAuth, gotReferer, gotTitle string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotReferer = r.Header.Get("HTTP-Referer")
		gotTitle = r.Header.Get("X-Title")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-1",
			"object": "chat.completion",
			"created": 1700000000,
			"model": "test-model",
			"choices": [{
				"index": 0,
				"message": {"role": "assistant", "content": "Hello from fake OpenAI!"},
				"finish_reason": "stop"
			}],
			"usage": {"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17}
		}`))
	}))
	defer srv.Close()

	temp := 0.3
	p, err := New(Config{
		Provider:    ProviderOpenAI,
		BaseURL:     srv.URL + "/v1",
		Model:       "test-model",
		APIKey:      "sk-test-secret-12345678",
		MaxTokens:   256,
		Temperature: &temp,
		Headers: map[string]string{
			"HTTP-Referer": "https://example.com",
			"X-Title":      "ai-receptionist",
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	resp, err := p.Complete(context.Background(), Request{
		System:   "You are helpful.",
		Messages: []Message{{Role: RoleUser, Content: "Hi"}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Content != "Hello from fake OpenAI!" {
		t.Errorf("content = %q", resp.Content)
	}
	if resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 5 || resp.Usage.TotalTokens != 17 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if gotAuth != "Bearer sk-test-secret-12345678" {
		t.Errorf("auth = %q", gotAuth)
	}
	if gotReferer != "https://example.com" || gotTitle != "ai-receptionist" {
		t.Errorf("custom headers = %q, %q", gotReferer, gotTitle)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (system+user), got %d", len(msgs))
	}
	first, _ := msgs[0].(map[string]any)
	if first["role"] != "system" || first["content"] != "You are helpful." {
		t.Errorf("system msg = %+v", first)
	}
}

func TestOpenAIOptionalAPIKeyForLocalServer(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-local",
			"object": "chat.completion",
			"created": 1700000000,
			"model": "llama3.2",
			"choices": [{"index": 0, "message": {"role": "assistant", "content": "local ok"}, "finish_reason": "stop"}]
		}`))
	}))
	defer srv.Close()

	p, err := NewOpenAI(Config{
		Provider: ProviderOpenAI,
		BaseURL:  srv.URL + "/v1",
		Model:    "llama3.2",
	})
	if err != nil {
		t.Fatalf("NewOpenAI: %v", err)
	}
	resp, err := p.Complete(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "ping"}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Content != "local ok" {
		t.Errorf("content = %q", resp.Content)
	}
	if gotAuth != "" {
		t.Errorf("expected empty Authorization header for local server, got %q", gotAuth)
	}
}

func TestOpenAIStreamAndToolCallDeltas(t *testing.T) {
	var turn int32
	var secondReqBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&turn, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if n == 2 {
			secondReqBody = body
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		writeChunk := func(payload string) {
			fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}

		if n == 1 {
			writeChunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Checking "},"finish_reason":null}]}`)
			writeChunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_42","type":"function","function":{"name":"get_hours","arguments":"{\"day\":"}}]},"finish_reason":null}]}`)
			writeChunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"monday\"}"}}]},"finish_reason":null}]}`)
			writeChunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}`)
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		writeChunk(`{"id":"c2","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"We are open 9 to 5."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":6,"total_tokens":26}}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, err := NewOpenAI(Config{Provider: ProviderOpenAI, BaseURL: srv.URL + "/v1", Model: "m", APIKey: "k"})
	if err != nil {
		t.Fatalf("NewOpenAI: %v", err)
	}

	req := Request{
		System:   "Receptionist",
		Messages: []Message{{Role: RoleUser, Content: "Monday hours?"}},
		Tools: []ToolDef{{
			Name:        "get_hours",
			Description: "Get hours",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"day": map[string]any{"type": "string"}}},
		}},
	}

	ch, err := p.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("Stream turn 1: %v", err)
	}
	var text strings.Builder
	var toolCalls []ToolCall
	var deltaCount int
	var usage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventTextDelta:
			text.WriteString(ev.Text)
		case EventToolCallDelta:
			deltaCount++
		case EventToolCallDone:
			toolCalls = append(toolCalls, *ev.ToolCall)
		case EventDone:
			usage = ev.Usage
		case EventError:
			t.Fatalf("unexpected stream error: %v", ev.Err)
		}
	}
	if text.String() != "Checking " {
		t.Errorf("text = %q", text.String())
	}
	if deltaCount != 2 {
		t.Errorf("expected 2 tool call deltas, got %d", deltaCount)
	}
	if len(toolCalls) != 1 || toolCalls[0].ID != "call_42" || toolCalls[0].Name != "get_hours" || toolCalls[0].Arguments != `{"day":"monday"}` {
		t.Fatalf("toolCalls = %+v", toolCalls)
	}
	if usage == nil || usage.TotalTokens != 18 {
		t.Errorf("usage = %+v", usage)
	}

	// Multi-turn tool result follow-up
	req.Messages = append(req.Messages,
		Message{Role: RoleAssistant, Content: text.String(), ToolCalls: toolCalls},
		Message{Role: RoleTool, ToolCallID: "call_42", Content: `{"open":"09:00","close":"17:00"}`},
	)
	ch2, err := p.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("Stream turn 2: %v", err)
	}
	var reply strings.Builder
	for ev := range ch2 {
		if ev.Type == EventTextDelta {
			reply.WriteString(ev.Text)
		} else if ev.Type == EventError {
			t.Fatalf("turn 2 err: %v", ev.Err)
		}
	}
	if reply.String() != "We are open 9 to 5." {
		t.Errorf("turn 2 reply = %q", reply.String())
	}
	msgs, _ := secondReqBody["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages in turn 2 (system, user, assistant+tool_call, tool), got %d", len(msgs))
	}
	toolMsg, _ := msgs[3].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_42" {
		t.Errorf("tool msg = %+v", toolMsg)
	}
}

func TestAnthropicCompleteAndSystemPrompt(t *testing.T) {
	var gotKey string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotKey = r.Header.Get("x-api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_1",
			"type": "message",
			"role": "assistant",
			"model": "claude-sonnet-4-5",
			"content": [{"type": "text", "text": "Hello from fake Anthropic!"}],
			"stop_reason": "end_turn",
			"usage": {"input_tokens": 14, "output_tokens": 6}
		}`))
	}))
	defer srv.Close()

	p, err := New(Config{
		Provider: ProviderAnthropic,
		BaseURL:  srv.URL,
		Model:    "claude-sonnet-4-5",
		APIKey:   "sk-ant-test-key-999999",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	resp, err := p.Complete(context.Background(), Request{
		System:   "Top level system prompt.",
		Messages: []Message{{Role: RoleUser, Content: "Hello"}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Content != "Hello from fake Anthropic!" {
		t.Errorf("content = %q", resp.Content)
	}
	if resp.Usage.InputTokens != 14 || resp.Usage.OutputTokens != 6 || resp.Usage.TotalTokens != 20 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if gotKey != "sk-ant-test-key-999999" {
		t.Errorf("x-api-key = %q", gotKey)
	}
	if gotBody["max_tokens"] != float64(DefaultAnthropicMaxTok) {
		t.Errorf("expected default max_tokens %d, got %v", DefaultAnthropicMaxTok, gotBody["max_tokens"])
	}
	sysArr, ok := gotBody["system"].([]any)
	if !ok || len(sysArr) != 1 {
		t.Fatalf("expected top-level system array, got %#v", gotBody["system"])
	}
}

func TestAnthropicStreamAndToolCallRoundTrip(t *testing.T) {
	var turn int32
	var secondReqBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&turn, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if n == 2 {
			secondReqBody = body
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		emit := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			if flusher != nil {
				flusher.Flush()
			}
		}

		if n == 1 {
			emit("message_start", `{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":25,"output_tokens":1}}}`)
			emit("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			emit("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Let me check."}}`)
			emit("content_block_stop", `{"type":"content_block_stop","index":0}`)
			emit("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_99","name":"get_hours","input":{}}}`)
			emit("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"day\":"}}`)
			emit("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"tuesday\"}"}}`)
			emit("content_block_stop", `{"type":"content_block_stop","index":1}`)
			emit("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`)
			emit("message_stop", `{"type":"message_stop"}`)
			return
		}
		emit("message_start", `{"type":"message_start","message":{"id":"m2","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":40,"output_tokens":1}}}`)
		emit("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		emit("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Tuesday is 8 to 5."}}`)
		emit("content_block_stop", `{"type":"content_block_stop","index":0}`)
		emit("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":8}}`)
		emit("message_stop", `{"type":"message_stop"}`)
	}))
	defer srv.Close()

	p, err := NewAnthropic(Config{Provider: ProviderAnthropic, BaseURL: srv.URL, Model: "claude", APIKey: "k"})
	if err != nil {
		t.Fatalf("NewAnthropic: %v", err)
	}

	req := Request{
		System:   "Receptionist",
		Messages: []Message{{Role: RoleUser, Content: "Tuesday hours?"}},
		Tools: []ToolDef{{
			Name:        "get_hours",
			Description: "Get hours",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"day": map[string]any{"type": "string"}}, "required": []string{"day"}},
		}},
	}

	ch, err := p.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("Stream turn 1: %v", err)
	}
	var text strings.Builder
	var toolCalls []ToolCall
	var usage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventTextDelta:
			text.WriteString(ev.Text)
		case EventToolCallDone:
			toolCalls = append(toolCalls, *ev.ToolCall)
		case EventDone:
			usage = ev.Usage
		case EventError:
			t.Fatalf("turn 1 err: %v", ev.Err)
		}
	}
	if text.String() != "Let me check." {
		t.Errorf("text = %q", text.String())
	}
	if len(toolCalls) != 1 || toolCalls[0].ID != "toolu_99" || toolCalls[0].Name != "get_hours" || toolCalls[0].Arguments != `{"day":"tuesday"}` {
		t.Fatalf("toolCalls = %+v", toolCalls)
	}
	if usage == nil || usage.InputTokens != 25 || usage.OutputTokens != 15 {
		t.Errorf("usage = %+v", usage)
	}

	// Follow-up turn with tool result -> Anthropic expects tool_result inside user role message.
	req.Messages = append(req.Messages,
		Message{Role: RoleAssistant, Content: text.String(), ToolCalls: toolCalls},
		Message{Role: RoleTool, ToolCallID: "toolu_99", Content: `{"hours":"08:00-17:00"}`},
	)
	ch2, err := p.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("Stream turn 2: %v", err)
	}
	var reply strings.Builder
	for ev := range ch2 {
		if ev.Type == EventTextDelta {
			reply.WriteString(ev.Text)
		} else if ev.Type == EventError {
			t.Fatalf("turn 2 err: %v", ev.Err)
		}
	}
	if reply.String() != "Tuesday is 8 to 5." {
		t.Errorf("reply = %q", reply.String())
	}
	msgs, _ := secondReqBody["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, assistant tool_use, user tool_result), got %d", len(msgs))
	}
	last, _ := msgs[2].(map[string]any)
	if last["role"] != "user" {
		t.Errorf("expected tool_result in user message, got role=%v", last["role"])
	}
}

func TestRetriesOn429And5xxAndNoRetryOn400(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream down"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	p, err := NewOpenAI(Config{
		Provider:    ProviderOpenAI,
		BaseURL:     srv.URL + "/v1",
		Model:       "m",
		APIKey:      "k",
		MaxRetries:  3,
		BaseBackoff: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewOpenAI: %v", err)
	}
	resp, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("expected recovery after retries, got %v", err)
	}
	if resp.Content != "recovered" || atomic.LoadInt32(&attempts) != 3 {
		t.Errorf("content=%q attempts=%d", resp.Content, attempts)
	}

	// Non-retryable 400 should not retry.
	var badAttempts int32
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&badAttempts, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
	}))
	defer badSrv.Close()

	p2, _ := NewOpenAI(Config{Provider: ProviderOpenAI, BaseURL: badSrv.URL + "/v1", Model: "m", APIKey: "k", MaxRetries: 3, BaseBackoff: 5 * time.Millisecond})
	if _, err := p2.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}}); err == nil {
		t.Fatal("expected error on 400")
	}
	if atomic.LoadInt32(&badAttempts) != 1 {
		t.Errorf("expected 1 attempt on 400, got %d", badAttempts)
	}
}

func TestTimeoutAndStreamContextCancel(t *testing.T) {
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	p, _ := NewOpenAI(Config{
		Provider:   ProviderOpenAI,
		BaseURL:    slowSrv.URL + "/v1",
		Model:      "m",
		APIKey:     "k",
		Timeout:    60 * time.Millisecond,
		MaxRetries: 0,
	})
	_, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err == nil {
		t.Fatal("expected timeout error")
	}

	// Context cancellation mid-stream (simulating barge-in).
	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"id\":\"s\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello \"},\"finish_reason\":null}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer streamSrv.Close()

	pStream, _ := NewOpenAI(Config{Provider: ProviderOpenAI, BaseURL: streamSrv.URL + "/v1", Model: "m", APIKey: "k", Timeout: 5 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := pStream.Stream(ctx, Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	ev := <-ch
	if ev.Type != EventTextDelta || ev.Text != "Hello " {
		t.Fatalf("first event = %+v", ev)
	}
	cancel()
	// Channel must close promptly after cancel.
	select {
	case _, open := <-ch:
		if open {
			for range ch {
			}
		}
	case <-time.After(1 * time.Second):
		t.Fatal("stream did not stop promptly on context cancel")
	}
}

func TestAPIKeyFileAndRedaction(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "llm.key")
	secret := "super-secret-token-xyz987654"
	if err := os.WriteFile(keyPath, []byte("  "+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveAPIKey(Config{Provider: ProviderAnthropic, APIKeyFile: keyPath})
	if err != nil {
		t.Fatalf("ResolveAPIKey: %v", err)
	}
	if got != secret {
		t.Errorf("got %q, want %q", got, secret)
	}

	// Ensure errors echoing the secret are redacted.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, "invalid key: %s Authorization: Bearer sk-leaked99999999", secret)
	}))
	defer errSrv.Close()

	p, _ := NewAnthropic(Config{Provider: ProviderAnthropic, BaseURL: errSrv.URL, Model: "claude", APIKeyFile: keyPath, MaxRetries: 0})
	_, err = p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err == nil {
		t.Fatal("expected 401 error")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "sk-leaked99999999") {
		t.Errorf("secret leaked in error: %s", err.Error())
	}

	red := RedactError(errors.New("x-api-key: "+secret), secret)
	if strings.Contains(red.Error(), secret) {
		t.Errorf("RedactError leaked secret: %s", red.Error())
	}
}

func TestSummarizerAdapter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "sum1",
			"object": "chat.completion",
			"created": 1,
			"model": "m",
			"choices": [{"index": 0, "message": {"role": "assistant", "content": "Caller asked about Monday hours."}, "finish_reason": "stop"}]
		}`))
	}))
	defer srv.Close()

	p, _ := NewOpenAI(Config{Provider: ProviderOpenAI, BaseURL: srv.URL + "/v1", Model: "m", APIKey: "k"})
	sum := NewSummarizer(p)
	got := sum.Summarize(context.Background(), "Acme Dental", "Caller: What are your Monday hours?")
	if got != "Caller asked about Monday hours." {
		t.Errorf("summary = %q", got)
	}
}
