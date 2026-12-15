package llm

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
)

type Usage struct {
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	ReasoningTokens     int64
}

type ToolUse struct {
	ID   string
	Name string
}

type ToolResult struct {
	ID      string
	IsError bool
}

type Call struct {
	Ref            span.Ref
	Provider       string
	Harness        string
	HarnessVersion string
	SessionID      string
	AgentID        string

	RequestModel  string
	ResponseModel string
	ResponseID    string
	Stream        bool

	Usage         Usage
	FinishReasons []string
	ToolUses      []ToolUse
	ToolResults   []ToolResult

	Start      time.Time
	FirstChunk time.Time
	End        time.Time

	HTTPStatus int
	ErrorType  string
}
