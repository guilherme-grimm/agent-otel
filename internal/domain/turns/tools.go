package turns

import (
	"container/list"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

const (
	// _defaultTTL bounds how long an unmatched start is kept. Starts never
	// matched (e.g. a tool denied by permissions) are dropped after it.
	_defaultTTL = 6 * time.Hour
	// _defaultMaxOpen bounds memory if ends never arrive.
	_defaultMaxOpen = 10_000
)

// ToolOption configures the tool start/end matcher.
type ToolOption func(*toolMatcher)

// WithToolTTL sets how long an unmatched tool start is kept.
func WithToolTTL(d time.Duration) ToolOption { return func(t *toolMatcher) { t.ttl = d } }

// WithMaxOpenTools caps unmatched tool starts kept; the oldest go first.
func WithMaxOpenTools(n int) ToolOption { return func(t *toolMatcher) { t.maxOpen = n } }

// toolMatcher matches tool starts to tool ends by tool_use id. Not safe for
// concurrent use: the Correlator holds its lock.
type toolMatcher struct {
	ttl     time.Duration
	maxOpen int
	now     func() time.Time

	open  map[string]*list.Element
	order *list.List // of event.Event, oldest start first

	// done remembers recently finished calls, so a call closed by one path
	// (proxy result, Stop) is not exported again when its end hook arrives.
	done      map[string]struct{}
	doneOrder *list.List // of string, oldest first
}

func newToolMatcher(now func() time.Time, opts ...ToolOption) *toolMatcher {
	t := &toolMatcher{
		ttl:       _defaultTTL,
		maxOpen:   _defaultMaxOpen,
		now:       now,
		open:      make(map[string]*list.Element),
		order:     list.New(),
		done:      make(map[string]struct{}),
		doneOrder: list.New(),
	}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

func (t *toolMatcher) start(e event.Event) {
	if el, ok := t.open[e.ToolUseID]; ok {
		t.order.Remove(el)
	}
	t.open[e.ToolUseID] = t.order.PushBack(e)
	t.evict()
}

// end builds the completed call. It ends at the end receipt. When the
// harness measured the execution, the call is backdated by that duration,
// but never before its start receipt: receipt gaps include hook process
// overhead and time spent waiting for permission, neither of which is
// execution time.
func (t *toolMatcher) end(e event.Event) (tool.Call, bool) {
	if _, dup := t.done[e.ToolUseID]; dup {
		return tool.Call{}, false
	}
	start, found := t.take(e.ToolUseID)
	t.markDone(e.ToolUseID)

	c := tool.Call{
		Harness:   e.Harness,
		SessionID: e.SessionID,
		TurnID:    first(e.TurnID, start.TurnID),
		AgentID:   first(e.AgentID, start.AgentID),
		AgentType: first(e.AgentType, start.AgentType),
		ID:        e.ToolUseID,
		Name:      first(e.ToolName, start.ToolName),
		Start:     e.Time,
		End:       e.Time,
		Outcome:   tool.OutcomeOK,
	}
	if e.Measured {
		c.Start = e.Time.Add(-e.Duration)
	}
	if found && (!e.Measured || c.Start.Before(start.Time)) {
		c.Start = start.Time
	}
	if e.Failed {
		c.Outcome = tool.OutcomeError
	}
	return c, true
}

func (t *toolMatcher) markDone(id string) {
	if _, ok := t.done[id]; ok {
		return
	}
	t.done[id] = struct{}{}
	t.doneOrder.PushBack(id)
	for len(t.done) > t.maxOpen {
		front := t.doneOrder.Front()
		t.doneOrder.Remove(front)
		old, _ := front.Value.(string)
		delete(t.done, old)
	}
}

// close ends an open tool that will never report its own end.
func (t *toolMatcher) close(id string, at time.Time, outcome tool.Outcome) (tool.Call, bool) {
	start, ok := t.take(id)
	if !ok {
		return tool.Call{}, false
	}
	t.markDone(id)
	return closed(start, at, outcome), true
}

// closeTurn ends every tool still open in a session's turn.
func (t *toolMatcher) closeTurn(session, turn string, at time.Time) []tool.Call {
	var out []tool.Call
	for el := t.order.Front(); el != nil; {
		next := el.Next()
		e, _ := el.Value.(event.Event)
		if e.SessionID == session && (turn == "" || e.TurnID == turn) {
			t.order.Remove(el)
			delete(t.open, e.ToolUseID)
			t.markDone(e.ToolUseID)
			out = append(out, closed(e, at, tool.OutcomeUnknown))
		}
		el = next
	}
	return out
}

func closed(start event.Event, at time.Time, outcome tool.Outcome) tool.Call {
	return tool.Call{
		Harness: start.Harness, SessionID: start.SessionID, TurnID: start.TurnID,
		AgentID: start.AgentID, AgentType: start.AgentType, ID: start.ToolUseID, Name: start.ToolName,
		Start: start.Time, End: at, Outcome: outcome,
	}
}

// take removes and returns id's start, unless it outlived the TTL:
// eviction only runs on new starts, so a stale entry may still be here.
func (t *toolMatcher) take(id string) (event.Event, bool) {
	el, ok := t.open[id]
	if !ok {
		return event.Event{}, false
	}
	delete(t.open, id)
	e, _ := t.order.Remove(el).(event.Event)
	if e.Time.Before(t.now().Add(-t.ttl)) {
		return event.Event{}, false
	}
	return e, true
}

func (t *toolMatcher) evict() {
	cutoff := t.now().Add(-t.ttl)
	for el := t.order.Front(); el != nil; el = t.order.Front() {
		e, _ := el.Value.(event.Event)
		if len(t.open) <= t.maxOpen && !e.Time.Before(cutoff) {
			return
		}
		t.order.Remove(el)
		delete(t.open, e.ToolUseID)
	}
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
