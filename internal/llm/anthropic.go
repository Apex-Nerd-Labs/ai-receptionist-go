package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"
)

// AnthropicProvider implements Provider for Anthropic and any
// Anthropic-compatible Messages API endpoint.
type AnthropicProvider struct {
	client      anthropic.Client
	model       string
	apiKey      string
	maxTokens   int
	temperature *float64
	timeout     time.Duration
	maxRetries  int
	baseBackoff time.Duration
}

// NewAnthropic builds an Anthropic-compatible Provider.
func NewAnthropic(cfg Config) (*AnthropicProvider, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, fmt.Errorf("llm anthropic: model is required")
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
		opts = append(opts, option.WithAPIKey("unused"), option.WithHeaderDel("x-api-key"))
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

	return &AnthropicProvider{
		client:      anthropic.NewClient(opts...),
		model:       model,
		apiKey:      apiKey,
		maxTokens:   cfg.MaxTokens,
		temperature: cfg.Temperature,
		timeout:     timeout,
		maxRetries:  maxRetries,
		baseBackoff: baseBackoff,
	}, nil
}

// Name returns "anthropic".
func (p *AnthropicProvider) Name() string { return ProviderAnthropic }

func (p *AnthropicProvider) buildParams(req Request) anthropic.MessageNewParams {
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = p.maxTokens
	}
	if maxTok <= 0 {
		// Anthropic Messages API requires max_tokens on every request.
		maxTok = DefaultAnthropicMaxTok
	}

	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(p.model),
		MaxTokens: int64(maxTok),
	}

	if s := strings.TrimSpace(req.System); s != "" {
		params.System = []anthropic.TextBlockParam{{Text: s}}
	}

	temp := req.Temperature
	if temp == nil {
		temp = p.temperature
	}
	if temp != nil {
		params.Temperature = param.NewOpt(*temp)
	}

	// Build Anthropic messages. Consecutive tool results are grouped into a
	// single user message because Anthropic requires tool_result blocks in a
	// user turn immediately following the assistant tool_use turn.
	msgs := make([]anthropic.MessageParam, 0, len(req.Messages))
	var pendingToolResults []anthropic.ContentBlockParamUnion
	flushToolResults := func() {
		if len(pendingToolResults) == 0 {
			return
		}
		msgs = append(msgs, anthropic.NewUserMessage(pendingToolResults...))
		pendingToolResults = nil
	}

	for _, m := range req.Messages {
		switch m.Role {
		case RoleSystem:
			if s := strings.TrimSpace(m.Content); s != "" {
				params.System = append(params.System, anthropic.TextBlockParam{Text: s})
			}
		case RoleTool:
			pendingToolResults = append(pendingToolResults, anthropic.NewToolResultBlock(m.ToolCallID, m.Content, false))
		case RoleUser:
			flushToolResults()
			msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
		case RoleAssistant:
			flushToolResults()
			blocks := make([]anthropic.ContentBlockParamUnion, 0, 1+len(m.ToolCalls))
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var input any = map[string]any{}
				if strings.TrimSpace(tc.Arguments) != "" {
					var parsed any
					if err := json.Unmarshal([]byte(tc.Arguments), &parsed); err == nil {
						input = parsed
					}
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, input, tc.Name))
			}
			if len(blocks) > 0 {
				msgs = append(msgs, anthropic.NewAssistantMessage(blocks...))
			}
		}
	}
	flushToolResults()
	params.Messages = msgs

	if len(req.Tools) > 0 {
		tools := make([]anthropic.ToolUnionParam, 0, len(req.Tools))
		for _, td := range req.Tools {
			schema := anthropic.ToolInputSchemaParam{}
			if props, ok := td.Parameters["properties"]; ok {
				schema.Properties = props
			}
			if reqRaw, ok := td.Parameters["required"]; ok {
				switch r := reqRaw.(type) {
				case []string:
					schema.Required = r
				case []any:
					reqFields := make([]string, 0, len(r))
					for _, item := range r {
						if s, ok := item.(string); ok {
							reqFields = append(reqFields, s)
						}
					}
					schema.Required = reqFields
				}
			}
			tp := anthropic.ToolParam{
				Name:        td.Name,
				InputSchema: schema,
			}
			if td.Description != "" {
				tp.Description = param.NewOpt(td.Description)
			}
			tools = append(tools, anthropic.ToolUnionParam{OfTool: &tp})
		}
		params.Tools = tools
	}

	return params
}

func extractAnthropicStatus(err error) (int, http.Header) {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		var hdr http.Header
		if apiErr.Response != nil {
			hdr = apiErr.Response.Header
		}
		return apiErr.StatusCode, hdr
	}
	return 0, nil
}

// Complete executes a non-streaming Anthropic Messages API call with retries.
func (p *AnthropicProvider) Complete(ctx context.Context, req Request) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	params := p.buildParams(req)
	msg, err := retryLoop(ctx, p.maxRetries, p.baseBackoff, p.apiKey, extractAnthropicStatus, func(c context.Context) (*anthropic.Message, error) {
		return p.client.Messages.New(c, params)
	})
	if err != nil {
		return nil, err
	}

	out := &Response{
		StopReason: string(msg.StopReason),
		Usage: Usage{
			InputTokens:  msg.Usage.InputTokens,
			OutputTokens: msg.Usage.OutputTokens,
			TotalTokens:  msg.Usage.InputTokens + msg.Usage.OutputTokens,
		},
	}
	var text strings.Builder
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case anthropic.TextBlock:
			text.WriteString(b.Text)
		case anthropic.ToolUseBlock:
			args := string(b.Input)
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				Arguments: args,
			})
		}
	}
	out.Content = text.String()
	return out, nil
}

// Stream opens a streaming Anthropic Messages API call and forwards text and
// tool-call deltas until completion or context cancellation.
func (p *AnthropicProvider) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	streamCtx, cancel := context.WithTimeout(ctx, p.timeout)
	params := p.buildParams(req)

	stream, err := retryLoop(streamCtx, p.maxRetries, p.baseBackoff, p.apiKey, extractAnthropicStatus, func(c context.Context) (*ssestream.Stream[anthropic.MessageStreamEventUnion], error) {
		s := p.client.Messages.NewStreaming(c, params)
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
		var usage Usage
		var sawUsage bool

		send := func(ev StreamEvent) bool {
			select {
			case out <- ev:
				return true
			case <-streamCtx.Done():
				return false
			}
		}

		for stream.Next() {
			ev := stream.Current()
			switch e := ev.AsAny().(type) {
			case anthropic.MessageStartEvent:
				if e.Message.Usage.InputTokens > 0 || e.Message.Usage.OutputTokens > 0 {
					usage.InputTokens = e.Message.Usage.InputTokens
					usage.OutputTokens = e.Message.Usage.OutputTokens
					usage.TotalTokens = usage.InputTokens + usage.OutputTokens
					sawUsage = true
				}
			case anthropic.ContentBlockStartEvent:
				if tb, ok := e.ContentBlock.AsAny().(anthropic.ToolUseBlock); ok {
					idx := int(e.Index)
					acc[idx] = &tcAcc{id: tb.ID, name: tb.Name}
					if !send(StreamEvent{
						Type: EventToolCallDelta,
						ToolCallDelta: &ToolCallDelta{
							Index: idx,
							ID:    tb.ID,
							Name:  tb.Name,
						},
					}) {
						return
					}
				}
			case anthropic.ContentBlockDeltaEvent:
				switch d := e.Delta.AsAny().(type) {
				case anthropic.TextDelta:
					if d.Text != "" {
						if !send(StreamEvent{Type: EventTextDelta, Text: d.Text}) {
							return
						}
					}
				case anthropic.InputJSONDelta:
					idx := int(e.Index)
					if cur, ok := acc[idx]; ok && d.PartialJSON != "" {
						cur.args.WriteString(d.PartialJSON)
						if !send(StreamEvent{
							Type: EventToolCallDelta,
							ToolCallDelta: &ToolCallDelta{
								Index:          idx,
								ID:             cur.id,
								Name:           cur.name,
								ArgumentsDelta: d.PartialJSON,
							},
						}) {
							return
						}
					}
				}
			case anthropic.ContentBlockStopEvent:
				idx := int(e.Index)
				if cur, ok := acc[idx]; ok {
					args := cur.args.String()
					if strings.TrimSpace(args) == "" {
						args = "{}"
					}
					delete(acc, idx)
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
			case anthropic.MessageDeltaEvent:
				if e.Delta.StopReason != "" {
					stopReason = string(e.Delta.StopReason)
				}
				if e.Usage.OutputTokens > 0 {
					usage.OutputTokens = e.Usage.OutputTokens
					usage.TotalTokens = usage.InputTokens + usage.OutputTokens
					sawUsage = true
				}
			}
		}

		if err := stream.Err(); err != nil {
			if streamCtx.Err() == nil {
				send(StreamEvent{Type: EventError, Err: RedactError(err, p.apiKey)})
			}
			return
		}

		var u *Usage
		if sawUsage {
			uCopy := usage
			u = &uCopy
		}
		send(StreamEvent{
			Type:       EventDone,
			StopReason: stopReason,
			Usage:      u,
		})
	}()

	return out, nil
}
