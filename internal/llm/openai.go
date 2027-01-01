package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/openai/openai-go/v3/shared"
)

// OpenAIProvider implements Provider for OpenAI and any OpenAI-compatible
// Chat Completions server (OpenRouter, Ollama, vLLM, LM Studio, Groq, Together).
type OpenAIProvider struct {
	client      openai.Client
	model       string
	apiKey      string
	maxTokens   int
	temperature *float64
	timeout     time.Duration
	maxRetries  int
	baseBackoff time.Duration
}

// NewOpenAI builds an OpenAI-compatible Provider.
func NewOpenAI(cfg Config) (*OpenAIProvider, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fmt.Errorf("llm openai: model is required")
	}
	apiKey, err := ResolveAPIKey(cfg)
	if err != nil {
		return nil, err
	}
	timeout, maxRetries, baseBackoff := normalizedDefaults(cfg)

	opts := []option.RequestOption{
		option.WithMaxRetries(0),
	}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	} else {
		// Local servers like Ollama and LM Studio often accept unauthenticated
		// requests; pass a placeholder key to satisfy the SDK constructor and
		// strip the Authorization header on the wire.
		opts = append(opts, option.WithAPIKey("unused"), option.WithHeaderDel("Authorization"))
	}
	if base := strings.TrimSpace(cfg.BaseURL); base != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(base, "/")+"/"))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			opts = append(opts, option.WithHeader(k, v))
		}
	}

	return &OpenAIProvider{
		client:      openai.NewClient(opts...),
		model:       model,
		apiKey:      apiKey,
		maxTokens:   cfg.MaxTokens,
		temperature: cfg.Temperature,
		timeout:     timeout,
		maxRetries:  maxRetries,
		baseBackoff: baseBackoff,
	}, nil
}

// Name returns "openai".
func (p *OpenAIProvider) Name() string { return ProviderOpenAI }

func (p *OpenAIProvider) buildParams(req Request) openai.ChatCompletionNewParams {
	msgs := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if s := strings.TrimSpace(req.System); s != "" {
		msgs = append(msgs, openai.SystemMessage(s))
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleSystem:
			msgs = append(msgs, openai.SystemMessage(m.Content))
		case RoleUser:
			msgs = append(msgs, openai.UserMessage(m.Content))
		case RoleAssistant:
			if len(m.ToolCalls) > 0 {
				var a openai.ChatCompletionAssistantMessageParam
				if m.Content != "" {
					a.Content.OfString = param.NewOpt(m.Content)
				}
				a.ToolCalls = make([]openai.ChatCompletionMessageToolCallUnionParam, 0, len(m.ToolCalls))
				for _, tc := range m.ToolCalls {
					a.ToolCalls = append(a.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID: tc.ID,
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      tc.Name,
								Arguments: tc.Arguments,
							},
						},
					})
				}
				msgs = append(msgs, openai.ChatCompletionMessageParamUnion{OfAssistant: &a})
			} else {
				msgs = append(msgs, openai.AssistantMessage(m.Content))
			}
		case RoleTool:
			msgs = append(msgs, openai.ToolMessage(m.Content, m.ToolCallID))
		}
	}

	params := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(p.model),
		Messages: msgs,
	}

	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = p.maxTokens
	}
	if maxTok > 0 {
		params.MaxTokens = param.NewOpt(int64(maxTok))
	}

	temp := req.Temperature
	if temp == nil {
		temp = p.temperature
	}
	if temp != nil {
		params.Temperature = param.NewOpt(*temp)
	}

	if len(req.Tools) > 0 {
		tools := make([]openai.ChatCompletionToolUnionParam, 0, len(req.Tools))
		for _, td := range req.Tools {
			fn := shared.FunctionDefinitionParam{
				Name: td.Name,
			}
			if td.Description != "" {
				fn.Description = param.NewOpt(td.Description)
			}
			if len(td.Parameters) > 0 {
				fn.Parameters = shared.FunctionParameters(td.Parameters)
			} else {
				fn.Parameters = shared.FunctionParameters{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, openai.ChatCompletionFunctionTool(fn))
		}
		params.Tools = tools
	}

	return params
}

func extractOpenAIStatus(err error) (int, http.Header) {
	var apiErr *openai.Error
	if errors.As(err, &apiErr) {
		var hdr http.Header
		if apiErr.Response != nil {
			hdr = apiErr.Response.Header
		}
		return apiErr.StatusCode, hdr
	}
	return 0, nil
}

// Complete executes a non-streaming Chat Completions call with retries.
func (p *OpenAIProvider) Complete(ctx context.Context, req Request) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	params := p.buildParams(req)
	comp, err := retryLoop(ctx, p.maxRetries, p.baseBackoff, p.apiKey, extractOpenAIStatus, func(c context.Context) (*openai.ChatCompletion, error) {
		return p.client.Chat.Completions.New(c, params)
	})
	if err != nil {
		return nil, err
	}

	out := &Response{
		Usage: Usage{
			InputTokens:  comp.Usage.PromptTokens,
			OutputTokens: comp.Usage.CompletionTokens,
			TotalTokens:  comp.Usage.TotalTokens,
		},
	}
	if len(comp.Choices) > 0 {
		ch := comp.Choices[0]
		out.Content = ch.Message.Content
		out.StopReason = ch.FinishReason
		for _, tc := range ch.Message.ToolCalls {
			fn := tc.AsFunction()
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        fn.ID,
				Name:      fn.Function.Name,
				Arguments: fn.Function.Arguments,
			})
		}
	}
	return out, nil
}

// Stream opens a streaming Chat Completions call and forwards text and tool-call
// deltas until completion or context cancellation.
func (p *OpenAIProvider) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	streamCtx, cancel := context.WithTimeout(ctx, p.timeout)
	params := p.buildParams(req)
	params.StreamOptions = openai.ChatCompletionStreamOptionsParam{
		IncludeUsage: param.NewOpt(true),
	}

	stream, err := retryLoop(streamCtx, p.maxRetries, p.baseBackoff, p.apiKey, extractOpenAIStatus, func(c context.Context) (*ssestream.Stream[openai.ChatCompletionChunk], error) {
		s := p.client.Chat.Completions.NewStreaming(c, params)
		if s.Err() != nil {
			_ = s.Close()
			return nil, s.Err()
		}
		return s, nil
	})
	if err != nil {
		cancel()
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go func() {
		defer close(out)
		defer cancel()
		defer stream.Close()

		type tcAcc struct {
			id   string
			name string
			args strings.Builder
		}
		acc := map[int]*tcAcc{}
		var stopReason string
		var usage *Usage

		send := func(ev StreamEvent) bool {
			select {
			case out <- ev:
				return true
			case <-streamCtx.Done():
				return false
			}
		}

		for stream.Next() {
			chunk := stream.Current()
			if chunk.Usage.TotalTokens > 0 || chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0 {
				usage = &Usage{
					InputTokens:  chunk.Usage.PromptTokens,
					OutputTokens: chunk.Usage.CompletionTokens,
					TotalTokens:  chunk.Usage.TotalTokens,
				}
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			ch := chunk.Choices[0]
			if ch.FinishReason != "" {
				stopReason = ch.FinishReason
			}
			if ch.Delta.Content != "" {
				if !send(StreamEvent{Type: EventTextDelta, Text: ch.Delta.Content}) {
					return
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				idx := int(tc.Index)
				cur, ok := acc[idx]
				if !ok {
					cur = &tcAcc{}
					acc[idx] = cur
				}
				if tc.ID != "" {
					cur.id = tc.ID
				}
				if tc.Function.Name != "" {
					cur.name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					cur.args.WriteString(tc.Function.Arguments)
				}
				if !send(StreamEvent{
					Type: EventToolCallDelta,
					ToolCallDelta: &ToolCallDelta{
						Index:          idx,
						ID:             tc.ID,
						Name:           tc.Function.Name,
						ArgumentsDelta: tc.Function.Arguments,
					},
				}) {
					return
				}
			}
		}

		if err := stream.Err(); err != nil {
			if streamCtx.Err() == nil {
				send(StreamEvent{Type: EventError, Err: RedactError(err, p.apiKey)})
			}
			return
		}

		if len(acc) > 0 {
			indices := make([]int, 0, len(acc))
			for idx := range acc {
				indices = append(indices, idx)
			}
			sort.Ints(indices)
			for _, idx := range indices {
				cur := acc[idx]
				args := cur.args.String()
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				if !send(StreamEvent{
					Type: EventToolCallDone,
					ToolCall: &ToolCall{
						ID:        cur.id,
						Name:      cur.name,
						Arguments: args,
					},
				}) {
					return
				}
			}
		}

		send(StreamEvent{
			Type:       EventDone,
			StopReason: stopReason,
			Usage:      usage,
		})
	}()

	return out, nil
}
