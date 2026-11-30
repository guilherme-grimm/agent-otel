// Package llm defines the normalized model-call contract: what one LLM API
// request/response means, independent of provider and of how it is exported.
package llm

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

// Provider names, matching the OTel gen_ai.provider.name values.
const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
)

// Usage is token accounting for one call. Zero means unknown or none.
type Usage struct {
	// InputTokens is the total prompt size, cached tokens included (OTel
	// gen_ai.usage.input_tokens semantics), whatever the provider reports.
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	// ReasoningTokens is the part of OutputTokens spent on thinking.
	ReasoningTokens int64
}

// ToolUse is a tool invocation the model requested in its response.
type ToolUse struct {
	ID   string
	Name string
}

// ToolResult is a tool outcome the harness sent back in the request.
type ToolResult struct {
	ID      string
	IsError bool
}

// Call is one model invocation.
//
// It never contains prompt or completion content, credentials, or provider
// request metadata: only identifiers and measurements.
type Call struct {
	// Ref places the call in a turn trace; zero when uncorrelated.
	Ref      span.Ref
	Provider string
	// Harness identifies the client, e.g. "claude-code"; empty if unknown.
	Harness        string
	HarnessVersion string
	SessionID      string
	// AgentID identifies a subagent; empty for the root agent.
	AgentID string

	RequestModel  string
	ResponseModel string
	ResponseID    string
	Stream        bool

	Usage         Usage
	FinishReasons []string
	ToolUses      []ToolUse
	// ToolResults are results for earlier tool uses carried by this request.
	ToolResults []ToolResult

	Start time.Time
	// FirstChunk is when the first content chunk arrived; zero if none.
	FirstChunk time.Time
	End        time.Time

	// HTTPStatus is zero when no response was received.
	HTTPStatus int
	// ErrorType is a low-cardinality failure class, empty on success:
	// a provider error type (e.g. "overloaded_error"), "http_<status>",
	// "transport", or "incomplete_response" (the body ended early).
	ErrorType string
}
