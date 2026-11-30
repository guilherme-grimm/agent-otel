// Package toolcall pairs tool start and end events into completed calls.
package toolcall

import (
	"container/list"
	"context"
	"sync"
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

// Option configures a Tracker.
type Option func(*Tracker)

// WithTTL sets how long an unmatched start is kept.
func WithTTL(d time.Duration) Option { return func(t *Tracker) { t.ttl = d } }

// WithMaxOpen caps unmatched starts kept at once; the oldest go first.
func WithMaxOpen(n int) Option { return func(t *Tracker) { t.maxOpen = n } }

// WithClock replaces time.Now. For tests.
func WithClock(now func() time.Time) Option { return func(t *Tracker) { t.now = now } }

// Tracker is an event.Sink that matches tool starts to tool ends by
// tool_use id and records each completed call. Other events are ignored.
type Tracker struct {
	rec     tool.Recorder
	ttl     time.Duration
	maxOpen int
	now     func() time.Time

	mu    sync.Mutex
	open  map[string]*list.Element
	order *list.List // of event.Event, oldest start first
}

var _ event.Sink = (*Tracker)(nil)

// NewTracker returns a Tracker recording to rec.
func NewTracker(rec tool.Recorder, opts ...Option) *Tracker {
	t := &Tracker{
		rec:     rec,
		ttl:     _defaultTTL,
		maxOpen: _defaultMaxOpen,
		now:     time.Now,
		open:    make(map[string]*list.Element),
		order:   list.New(),
	}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

// Emit implements event.Sink. It never blocks on the recorder's downstream
// beyond the recorder call itself and never fails.
func (t *Tracker) Emit(ctx context.Context, e event.Event) error {
	switch e.Kind {
	case event.KindToolStart:
		t.start(e)
	case event.KindToolEnd:
		t.rec.RecordTool(ctx, t.end(e))
	case event.KindSessionStart, event.KindSessionEnd, event.KindTurnStart, event.KindTurnEnd,
		event.KindSubagentStart, event.KindSubagentEnd:
	}
	return nil
}

// Open reports how many starts are waiting for their end.
func (t *Tracker) Open() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.open)
}

func (t *Tracker) start(e event.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if el, ok := t.open[e.ToolUseID]; ok {
		t.order.Remove(el)
	}
	t.open[e.ToolUseID] = t.order.PushBack(e)
	t.evictLocked()
}

// end builds the completed call. It ends at the end receipt. When the
// harness measured the execution, the call is backdated by that duration,
// but never before its start receipt: receipt gaps include hook process
// overhead and time spent waiting for permission, neither of which is
// execution time.
func (t *Tracker) end(e event.Event) tool.Call {
	t.mu.Lock()
	start, found := t.takeLocked(e.ToolUseID)
	t.mu.Unlock()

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
	return c
}

// takeLocked removes and returns id's start, unless it outlived the TTL:
// eviction only runs on new starts, so a stale entry may still be here.
func (t *Tracker) takeLocked(id string) (event.Event, bool) {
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

func (t *Tracker) evictLocked() {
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
