// Package anthropic turns observed Anthropic Messages API exchanges into
// normalized llm.Call values. It never retains prompt or completion content.
package anthropic

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

const (
	_messagesPath = "/v1/messages"

	_errTransport  = "transport"
	_errIncomplete = "incomplete_response"
)

// Parse converts an exchange into a Call. It returns llm.ErrNotACall for
// exchanges that are not model invocations. Malformed or truncated bodies
// never fail: the Call carries whatever could be extracted.
func Parse(ex exchange.Exchange) (llm.Call, error) {
	if ex.Method != http.MethodPost || strings.TrimSuffix(ex.Path, "/") != _messagesPath {
		return llm.Call{}, llm.ErrNotACall
	}

	c := llm.Call{
		Provider:   llm.ProviderAnthropic,
		Start:      ex.Start,
		End:        ex.End,
		HTTPStatus: ex.Status,
		SessionID:  ex.RequestHeader.Get("X-Claude-Code-Session-Id"),
		AgentID:    ex.RequestHeader.Get("X-Claude-Code-Agent-Id"),
	}
	c.Harness, c.HarnessVersion = harness.Detect(ex.RequestHeader)
	parseRequest(&c, ex)

	switch {
	case ex.Status == 0:
		c.ErrorType = _errTransport
	case isEventStream(ex.ResponseHeader):
		parseStream(&c, ex)
	default:
		parseJSONResponse(&c, ex)
	}
	// Anthropic reports input_tokens without cached tokens; OTel semantics
	// (and llm.Usage) count all of them.
	c.Usage.InputTokens += c.Usage.CacheReadTokens + c.Usage.CacheCreationTokens
	if c.ErrorType == "" && ex.Status >= http.StatusBadRequest {
		c.ErrorType = "http_" + strconv.Itoa(ex.Status)
	}
	return c, nil
}

type request struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Metadata struct {
		UserID string `json:"user_id"`
	} `json:"metadata"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

type contentBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
}

func parseRequest(c *llm.Call, ex exchange.Exchange) {
	body, res := decodeBody(ex.RequestBody, ex.RequestHeader)
	if res != decodeOK {
		return
	}
	var req request
	if err := json.Unmarshal(body.body, &req); err != nil {
		return
	}
	c.RequestModel = req.Model
	c.Stream = req.Stream
	if c.SessionID == "" {
		c.SessionID = sessionFromMetadata(req.Metadata.UserID)
	}
	c.ToolResults = toolResults(req)
}

// toolResults returns the results answering the latest assistant turn.
// System messages may be interleaved, so everything after the last
// assistant message is scanned.
func toolResults(req request) []llm.ToolResult {
	last := -1
	for i, m := range req.Messages {
		if m.Role == "assistant" {
			last = i
		}
	}
	var out []llm.ToolResult
	for _, m := range req.Messages[last+1:] {
		var blocks []contentBlock
		if m.Role != "user" || json.Unmarshal(m.Content, &blocks) != nil {
			continue // other roles, or plain string content
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && b.ToolUseID != "" {
				out = append(out, llm.ToolResult{ID: b.ToolUseID, IsError: b.IsError})
			}
		}
	}
	return out
}

// sessionFromMetadata extracts only session_id from Claude Code's
// metadata.user_id, a JSON string that also holds account and device IDs.
// Nothing else is kept.
func sessionFromMetadata(userID string) string {
	var meta struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal([]byte(userID), &meta) != nil {
		return ""
	}
	return meta.SessionID
}

func isEventStream(h http.Header) bool {
	return strings.HasPrefix(strings.ToLower(h.Get("Content-Type")), "text/event-stream")
}

type usage struct {
	InputTokens         *int64 `json:"input_tokens"`
	OutputTokens        *int64 `json:"output_tokens"`
	CacheReadTokens     *int64 `json:"cache_read_input_tokens"`
	CacheCreationTokens *int64 `json:"cache_creation_input_tokens"`
	OutputDetails       *struct {
		ThinkingTokens *int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// apply overwrites the fields present in u: message_delta usage is
// cumulative, so later values supersede earlier ones.
func (u *usage) apply(dst *llm.Usage) {
	if u == nil {
		return
	}
	set := func(src, d *int64) {
		if src != nil {
			*d = *src
		}
	}
	set(u.InputTokens, &dst.InputTokens)
	set(u.OutputTokens, &dst.OutputTokens)
	set(u.CacheReadTokens, &dst.CacheReadTokens)
	set(u.CacheCreationTokens, &dst.CacheCreationTokens)
	if u.OutputDetails != nil {
		set(u.OutputDetails.ThinkingTokens, &dst.ReasoningTokens)
	}
}

type message struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Usage      *usage `json:"usage"`
	Content    []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content"`
}

type apiError struct {
	Type string `json:"type"`
}

type streamEvent struct {
	Type         string   `json:"type"`
	Message      *message `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *usage    `json:"usage"`
	Error *apiError `json:"error"`
}

func parseStream(c *llm.Call, ex exchange.Exchange) {
	// A capped capture explains a missing message_stop; a failed exchange
	// does not get that excuse.
	captureOnly := ex.ResponseTruncated && ex.Err == nil
	failed := func() bool {
		return c.ErrorType == "" && !captureOnly && ex.Status < http.StatusBadRequest
	}

	body, res := decodeBody(ex.ResponseBody, ex.ResponseHeader)
	switch res {
	case decodeOK:
	case decodeCorrupt:
		if failed() {
			c.ErrorType = _errIncomplete
		}
		return
	case decodeUnsupported:
		return
	}
	st := streamState{call: c, chunks: ex.Chunks, body: body}
	for _, ev := range splitSSE(body.body) {
		var se streamEvent
		if json.Unmarshal(ev.data, &se) == nil {
			st.handle(se, ev.offset)
		}
	}

	if !st.stopped && failed() {
		c.ErrorType = _errIncomplete
	}
}

type streamState struct {
	call    *llm.Call
	chunks  []exchange.Chunk
	body    decoded
	stopped bool
}

func (s *streamState) handle(se streamEvent, offset int) {
	switch se.Type {
	case "message_start":
		s.messageStart(se.Message)
	case "content_block_start":
		s.blockStart(se)
	case "content_block_delta":
		if s.call.FirstChunk.IsZero() {
			s.call.FirstChunk = chunkTime(s.chunks, s.body.wireOffset(offset))
		}
	case "message_delta":
		s.messageDelta(se)
	case "message_stop":
		s.stopped = true
	case "error":
		if se.Error != nil && se.Error.Type != "" {
			s.call.ErrorType = se.Error.Type
		}
	}
}

func (s *streamState) messageStart(m *message) {
	if m == nil {
		return
	}
	s.call.ResponseID, s.call.ResponseModel = m.ID, m.Model
	m.Usage.apply(&s.call.Usage)
}

func (s *streamState) blockStart(se streamEvent) {
	if b := se.ContentBlock; b != nil && b.Type == "tool_use" {
		s.call.ToolUses = append(s.call.ToolUses, llm.ToolUse{ID: b.ID, Name: b.Name})
	}
}

func (s *streamState) messageDelta(se streamEvent) {
	if se.Delta != nil && se.Delta.StopReason != "" {
		s.call.FinishReasons = []string{se.Delta.StopReason}
	}
	se.Usage.apply(&s.call.Usage)
}

func parseJSONResponse(c *llm.Call, ex exchange.Exchange) {
	body, res := decodeBody(ex.ResponseBody, ex.ResponseHeader)
	if res != decodeOK {
		return
	}
	var env struct {
		Type  string    `json:"type"`
		Error *apiError `json:"error"`
		message
	}
	if json.Unmarshal(body.body, &env) != nil {
		if ex.Err != nil && ex.Status < http.StatusBadRequest {
			c.ErrorType = _errIncomplete
		}
		return
	}
	if env.Type == "error" {
		if env.Error != nil && env.Error.Type != "" {
			c.ErrorType = env.Error.Type
		}
		return
	}
	c.ResponseID, c.ResponseModel = env.ID, env.Model
	env.Usage.apply(&c.Usage)
	if env.StopReason != "" {
		c.FinishReasons = []string{env.StopReason}
	}
	for _, b := range env.Content {
		if b.Type == "tool_use" {
			c.ToolUses = append(c.ToolUses, llm.ToolUse{ID: b.ID, Name: b.Name})
		}
	}
}

// chunkTime returns when the byte at offset arrived: the time of the last
// chunk starting at or before it.
func chunkTime(chunks []exchange.Chunk, offset int) time.Time {
	i := sort.Search(len(chunks), func(i int) bool { return chunks[i].Offset > offset })
	if i == 0 {
		return time.Time{}
	}
	return chunks[i-1].At
}
