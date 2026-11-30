package anthropic_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/anthropic"
	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

var (
	_t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	_t1 = _t0.Add(400 * time.Millisecond)
	_t2 = _t0.Add(900 * time.Millisecond)
	_t3 = _t0.Add(2 * time.Second)
)

// Fake identifiers in the same shape Claude Code sends. They must never
// surface in a parsed Call.
const (
	_accountUUID = "00000000-acc0-0000-0000-000000000000"
	_deviceID    = "devicedevicedevicedevice"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return b
}

func requestBody(metaSession, messages string) []byte {
	userID := fmt.Sprintf(`{\"device_id\":\"%s\",\"account_uuid\":\"%s\",\"session_id\":\"%s\"}`,
		_deviceID, _accountUUID, metaSession)
	return fmt.Appendf(nil,
		`{"model":"claude-haiku-5-5","stream":true,"metadata":{"user_id":"%s"},"messages":%s}`,
		userID, messages)
}

func claudeHeaders() http.Header {
	return http.Header{
		"User-Agent":               {"claude-cli/2.1.332 (external, sdk-cli)"},
		"X-Claude-Code-Session-Id": {"sess-1"},
		"Authorization":            {exchange.Redacted},
	}
}

func sseHeaders() http.Header {
	return http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}
}

// streamExchange builds a successful streamed exchange around body.
func streamExchange(body []byte) exchange.Exchange {
	return exchange.Exchange{
		Method:         http.MethodPost,
		Path:           "/v1/messages",
		RequestHeader:  claudeHeaders(),
		RequestBody:    requestBody("sess-meta", `[{"role":"user","content":"hi"}]`),
		Status:         http.StatusOK,
		ResponseHeader: sseHeaders(),
		ResponseBody:   body,
		Chunks: []exchange.Chunk{
			{Offset: 0, At: _t1},
			{Offset: 700, At: _t1.Add(10 * time.Millisecond)},
			{Offset: 760, At: _t2},
		},
		Start:   _t0,
		Headers: _t1,
		End:     _t3,
	}
}

// eventTime is the synthetic arrival time of the i-th SSE event.
func eventTime(i int) time.Time {
	return _t1.Add(time.Duration(i) * 10 * time.Millisecond)
}

func splitEvents(body []byte) [][]byte {
	var out [][]byte
	for ev := range bytes.SplitAfterSeq(body, []byte("\n\n")) {
		if len(ev) > 0 {
			out = append(out, ev)
		}
	}
	return out
}

func firstDeltaEvent(body []byte) int {
	for i, ev := range splitEvents(body) {
		if bytes.HasPrefix(bytes.TrimSpace(ev), []byte("event: content_block_delta")) {
			return i
		}
	}
	return -1
}

// gzipStream compresses body one SSE event per flush, the way a streaming
// server does, and returns wire chunks: event i arrives at eventTime(i).
func gzipStream(t *testing.T, body []byte) ([]byte, []exchange.Chunk) {
	t.Helper()
	events := splitEvents(body)
	var buf bytes.Buffer
	chunks := make([]exchange.Chunk, 0, len(events))
	zw := gzip.NewWriter(&buf)
	for i, ev := range events {
		chunks = append(chunks, exchange.Chunk{Offset: buf.Len(), At: eventTime(i)})
		_, err := zw.Write(ev)
		require.NoError(t, err)
		require.NoError(t, zw.Flush())
	}
	require.NoError(t, zw.Close())
	return buf.Bytes(), chunks
}

func baseCall() llm.Call {
	return llm.Call{
		Provider:       llm.ProviderAnthropic,
		Harness:        harness.ClaudeCode,
		HarnessVersion: "2.1.332",
		SessionID:      "sess-1",
		RequestModel:   "claude-haiku-5-5",
		Stream:         true,
		Start:          _t0,
		End:            _t3,
		HTTPStatus:     http.StatusOK,
	}
}

func TestParse(t *testing.T) {
	t.Parallel()

	toolUse := fixture(t, "tool_use_agent.sse")
	endTurn := fixture(t, "end_turn_text.sse")

	tests := []struct {
		name string
		ex   func(t *testing.T) exchange.Exchange
		want func(c *llm.Call)
	}{
		{
			name: "streamed tool use",
			ex:   func(*testing.T) exchange.Exchange { return streamExchange(toolUse) },
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5NfBy33uFC4BXU53U"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 29376, OutputTokens: 356, CacheCreationTokens: 29376, ReasoningTokens: 150}
				c.FinishReasons = []string{"tool_use"}
				c.ToolUses = []llm.ToolUse{{ID: "toolu_011f7dWx3KammVzL3uX511Nw", Name: "Agent"}}
				c.FirstChunk = _t1.Add(10 * time.Millisecond) // first delta at byte 751
			},
		},
		{
			name: "streamed end turn",
			ex:   func(*testing.T) exchange.Exchange { return streamExchange(endTurn) },
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 184, CacheReadTokens: 30159, CacheCreationTokens: 100, ReasoningTokens: 122}
				c.FinishReasons = []string{"end_turn"}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
			},
		},
		{
			name: "gzip encoded stream keeps usage and maps timing to wire chunks",
			ex: func(t *testing.T) exchange.Exchange {
				t.Helper()
				body, chunks := gzipStream(t, endTurn)
				ex := streamExchange(body)
				ex.Chunks = chunks
				ex.ResponseHeader.Set("Content-Encoding", "gzip")
				return ex
			},
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 184, CacheReadTokens: 30159, CacheCreationTokens: 100, ReasoningTokens: 122}
				c.FinishReasons = []string{"end_turn"}
				c.FirstChunk = eventTime(firstDeltaEvent(endTurn))
			},
		},
		{
			name: "subagent and tool results after last assistant message",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn)
				ex.RequestHeader.Set("X-Claude-Code-Agent-Id", "agent-7")
				ex.RequestBody = requestBody("sess-meta", `[
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"old","is_error":false}]},
					{"role":"assistant","content":[{"type":"tool_use","id":"t1"},{"type":"tool_use","id":"t2"}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1"}]},
					{"role":"system","content":[{"type":"text","text":"reminder"}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","is_error":true}]}
				]`)
				return ex
			},
			want: func(c *llm.Call) {
				c.AgentID = "agent-7"
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 184, CacheReadTokens: 30159, CacheCreationTokens: 100, ReasoningTokens: 122}
				c.FinishReasons = []string{"end_turn"}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
				c.ToolResults = []llm.ToolResult{{ID: "t1"}, {ID: "t2", IsError: true}}
			},
		},
		{
			name: "session falls back to metadata when header is missing",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn)
				ex.RequestHeader.Del("X-Claude-Code-Session-Id")
				ex.ResponseBody = nil
				ex.ResponseTruncated = true
				return ex
			},
			want: func(c *llm.Call) { c.SessionID = "sess-meta" },
		},
		{
			name: "stream cut short is incomplete",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn[:1500])
				ex.Err = errors.New("client went away")
				return ex
			},
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 3, CacheReadTokens: 30159, CacheCreationTokens: 100}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
				c.ErrorType = "incomplete_response"
			},
		},
		{
			name: "capture truncation is not a failure",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn[:1500])
				ex.ResponseTruncated = true
				return ex
			},
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 3, CacheReadTokens: 30159, CacheCreationTokens: 100}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
			},
		},
		{
			name: "capture truncation does not hide a failed stream",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn[:1500])
				ex.ResponseTruncated = true
				ex.Err = errors.New("connection reset")
				return ex
			},
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 3, CacheReadTokens: 30159, CacheCreationTokens: 100}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
				c.ErrorType = "incomplete_response"
			},
		},
		{
			name: "corrupt gzip stream is incomplete",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange([]byte{0x1f, 0x8b, 0x08})
				ex.ResponseHeader.Set("Content-Encoding", "gzip")
				return ex
			},
			want: func(c *llm.Call) { c.ErrorType = "incomplete_response" },
		},
		{
			name: "non streaming body cut short is incomplete",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(nil)
				ex.RequestBody = []byte(`{"model":"claude-haiku-5-5","messages":[]}`)
				ex.ResponseHeader = http.Header{"Content-Type": {"application/json"}}
				ex.ResponseBody = []byte(`{"id":"msg_1","type":"message","mod`)
				ex.Err = errors.New("unexpected EOF")
				return ex
			},
			want: func(c *llm.Call) {
				c.Stream = false
				c.ErrorType = "incomplete_response"
			},
		},
		{
			name: "error event mid stream",
			ex: func(*testing.T) exchange.Exchange {
				body := append(bytes.Clone(endTurn[:1500]), []byte("\n\nevent: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")...)
				return streamExchange(body)
			},
			want: func(c *llm.Call) {
				c.ResponseID = "msg_011ChZh5nrF6bqgg2hAmxHad"
				c.ResponseModel = "claude-haiku-5-5"
				c.Usage = llm.Usage{InputTokens: 2 + 30159 + 100, OutputTokens: 3, CacheReadTokens: 30159, CacheCreationTokens: 100}
				c.FirstChunk = _t1.Add(10 * time.Millisecond)
				c.ErrorType = "overloaded_error"
			},
		},
		{
			name: "http error with provider error body",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(nil)
				ex.Status = 529
				ex.ResponseHeader = http.Header{"Content-Type": {"application/json"}}
				ex.ResponseBody = []byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
				ex.Chunks = nil
				return ex
			},
			want: func(c *llm.Call) {
				c.HTTPStatus = 529
				c.ErrorType = "overloaded_error"
			},
		},
		{
			name: "http error without body",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(nil)
				ex.Status = http.StatusBadGateway
				ex.ResponseHeader = http.Header{}
				return ex
			},
			want: func(c *llm.Call) {
				c.HTTPStatus = http.StatusBadGateway
				c.ErrorType = "http_502"
			},
		},
		{
			name: "transport failure",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(nil)
				ex.Status = 0
				ex.ResponseHeader = nil
				ex.Chunks = nil
				ex.Err = errors.New("connection refused")
				return ex
			},
			want: func(c *llm.Call) {
				c.HTTPStatus = 0
				c.ErrorType = "transport"
			},
		},
		{
			name: "non streaming response",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(nil)
				ex.RequestBody = []byte(`{"model":"claude-haiku-5-5","messages":[]}`)
				ex.ResponseHeader = http.Header{"Content-Type": {"application/json"}}
				ex.ResponseBody = []byte(`{"id":"msg_1","type":"message","model":"claude-haiku-5-5-20261101",
					"stop_reason":"tool_use","content":[{"type":"text","text":"x"},{"type":"tool_use","id":"tu1","name":"Bash"}],
					"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":7}}`)
				return ex
			},
			want: func(c *llm.Call) {
				c.Stream = false
				c.ResponseID = "msg_1"
				c.ResponseModel = "claude-haiku-5-5-20261101"
				c.Usage = llm.Usage{InputTokens: 10 + 7, OutputTokens: 5, CacheReadTokens: 7}
				c.FinishReasons = []string{"tool_use"}
				c.ToolUses = []llm.ToolUse{{ID: "tu1", Name: "Bash"}}
			},
		},
		{
			name: "garbage bodies never fail",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange([]byte("data: {not json\n\nevent: x\n"))
				ex.RequestBody = []byte("{{{")
				ex.ResponseTruncated = true
				return ex
			},
			want: func(c *llm.Call) {
				c.RequestModel = ""
				c.Stream = false
			},
		},
		{
			name: "unsupported encoding leaves body fields empty",
			ex: func(*testing.T) exchange.Exchange {
				ex := streamExchange(endTurn)
				ex.ResponseHeader.Set("Content-Encoding", "br")
				return ex
			},
			want: func(*llm.Call) {},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := anthropic.Parse(tt.ex(t))

			require.NoError(t, err)
			want := baseCall()
			tt.want(&want)
			assert.Equal(t, want, got)
			dump := fmt.Sprintf("%+v", got)
			assert.NotContains(t, dump, _accountUUID)
			assert.NotContains(t, dump, _deviceID)
		})
	}
}

func TestParseNotACall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "health check", method: http.MethodGet, path: "/api/hello"},
		{name: "count tokens", method: http.MethodPost, path: "/v1/messages/count_tokens"},
		{name: "get messages", method: http.MethodGet, path: "/v1/messages"},
		{name: "models", method: http.MethodGet, path: "/v1/models"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := anthropic.Parse(exchange.Exchange{Method: tt.method, Path: tt.path})

			require.ErrorIs(t, err, llm.ErrNotACall)
		})
	}
}
