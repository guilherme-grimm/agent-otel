package turns

import (
	"container/list"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

const (
	_defaultTTL     = 6 * time.Hour
	_defaultMaxOpen = 10_000
)

type ToolOption func(*toolMatcher)

func WithToolTTL(d time.Duration) ToolOption { return func(t *toolMatcher) { t.ttl = d } }

func WithMaxOpenTools(n int) ToolOption { return func(t *toolMatcher) { t.maxOpen = n } }

type toolMatcher struct {
	ttl     time.Duration
	maxOpen int
	now     func() time.Time

	open  map[string]*list.Element
	order *list.List

	done      map[string]struct{}
	doneOrder *list.List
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

func (t *toolMatcher) close(id string, at time.Time, outcome tool.Outcome) (tool.Call, bool) {
	start, ok := t.take(id)
	if !ok {
		return tool.Call{}, false
	}
	t.markDone(id)
	return closed(start, at, outcome), true
}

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
