// Package llm provides a generic text LLM provider interface with
// OpenAI-compatible (Chat Completions) and Anthropic-compatible (Messages API)
// implementations.
package llm

import "context"

// Role identifies the speaker of a chat message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolDef describes a callable function tool using JSON Schema parameters.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// ToolCall represents a single function tool invocation emitted by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// ToolCallDelta represents an incremental streamed fragment of a tool call.
type ToolCallDelta struct {
	Index          int
	ID             string
	Name           string
	ArgumentsDelta string
}

// Message is one turn in a multi-turn conversation.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// Usage reports token consumption when returned by the endpoint.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

// Request is the provider-agnostic completion/streaming request.
type Request struct {
	System      string
	Messages    []Message
	Tools       []ToolDef
	MaxTokens   int
	Temperature *float64
}

// Response is the provider-agnostic non-streaming completion result.
type Response struct {
	Content    string
	ToolCalls  []ToolCall
	StopReason string
	Usage      Usage
}

// StreamEventType discriminates events produced by Provider.Stream.
type StreamEventType string

const (
	EventTextDelta     StreamEventType = "text_delta"
	EventToolCallDelta StreamEventType = "tool_call_delta"
	EventToolCallDone  StreamEventType = "tool_call_done"
	EventDone          StreamEventType = "done"
	EventError         StreamEventType = "error"
)

// StreamEvent is emitted over the channel returned by Provider.Stream.
type StreamEvent struct {
	Type          StreamEventType
	Text          string
	ToolCall      *ToolCall
	ToolCallDelta *ToolCallDelta
	StopReason    string
	Usage         *Usage
	Err           error
}

// Provider is implemented by OpenAI-compatible and Anthropic-compatible LLM clients.
type Provider interface {
	// Name returns the provider kind ("openai" or "anthropic").
	Name() string
	// Complete runs a non-streaming completion request.
	Complete(ctx context.Context, req Request) (*Response, error)
	// Stream runs a streaming request, returning a channel closed when the turn
	// finishes or ctx is cancelled.
	Stream(ctx context.Context, req Request) (<-chan StreamEvent, error)
}
