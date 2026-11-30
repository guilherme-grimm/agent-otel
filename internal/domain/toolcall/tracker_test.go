package toolcall_test

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/toolcall"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

var _t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

type sink struct {
	mu    sync.Mutex
	calls []tool.Call
}

func (s *sink) RecordTool(_ context.Context, c tool.Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c)
}

func (s *sink) got() []tool.Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tool.Call(nil), s.calls...)
}

func pre(id string, at time.Time) event.Event {
	return event.Event{
		Kind: event.KindToolStart, Harness: "claude-code", SessionID: "s1", TurnID: "p1",
		ToolUseID: id, ToolName: "Bash", Time: at,
	}
}

func post(id string, at time.Time, d time.Duration) event.Event {
	return event.Event{
		Kind: event.KindToolEnd, Harness: "claude-code", SessionID: "s1",
		ToolUseID: id, Time: at, Duration: d, Measured: true,
	}
}

func TestTracker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		opts     []toolcall.Option
		events   []event.Event
		want     []tool.Call
		wantOpen int
	}{
		{
			// Receipt gaps include hook overhead; the measured duration wins.
			name:   "measured call is backdated from the end receipt",
			events: []event.Event{pre("t1", _t0), post("t1", _t0.Add(100*time.Millisecond), 5*time.Millisecond)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0.Add(95 * time.Millisecond), End: _t0.Add(100 * time.Millisecond), Outcome: tool.OutcomeOK,
			}},
		},
		{
			// A five minute permission prompt is not execution time.
			name:   "permission wait stays outside the span",
			events: []event.Event{pre("t1", _t0), post("t1", _t0.Add(5*time.Minute), 5*time.Millisecond)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0.Add(5*time.Minute - 5*time.Millisecond), End: _t0.Add(5 * time.Minute), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name:   "measured duration never starts before the start receipt",
			events: []event.Event{pre("t1", _t0), post("t1", _t0.Add(time.Second), 3*time.Second)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0, End: _t0.Add(time.Second), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name:   "measured zero duration is a point in time",
			events: []event.Event{pre("t1", _t0), post("t1", _t0.Add(100*time.Millisecond), 0)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0.Add(100 * time.Millisecond), End: _t0.Add(100 * time.Millisecond), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name: "unmeasured call ends at the end receipt",
			events: []event.Event{pre("t1", _t0), func() event.Event {
				e := post("t1", _t0.Add(2*time.Second), 0)
				e.Measured = false
				return e
			}()},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0, End: _t0.Add(2 * time.Second), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name:   "start older than the ttl is not paired",
			opts:   []toolcall.Option{toolcall.WithTTL(time.Minute), toolcall.WithClock(func() time.Time { return _t0.Add(time.Hour) })},
			events: []event.Event{pre("t1", _t0), post("t1", _t0.Add(time.Hour), 0)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", ID: "t1",
				Start: _t0.Add(time.Hour), End: _t0.Add(time.Hour), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name:   "end without start is backdated by the reported duration",
			events: []event.Event{post("t1", _t0.Add(time.Second), 300*time.Millisecond)},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", ID: "t1",
				Start: _t0.Add(700 * time.Millisecond), End: _t0.Add(time.Second), Outcome: tool.OutcomeOK,
			}},
		},
		{
			name: "failure outcome",
			events: []event.Event{pre("t1", _t0), func() event.Event {
				e := post("t1", _t0.Add(time.Second), 0)
				e.Failed = true
				return e
			}()},
			want: []tool.Call{{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash",
				Start: _t0.Add(time.Second), End: _t0.Add(time.Second), Outcome: tool.OutcomeError,
			}},
		},
		{
			name:     "start without end stays open",
			events:   []event.Event{pre("t1", _t0)},
			wantOpen: 1,
		},
		{
			name:     "duplicate start keeps one entry with the latest time",
			events:   []event.Event{pre("t1", _t0), pre("t1", _t0.Add(time.Second)), post("t1", _t0.Add(3*time.Second), 0)},
			want:     []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash", Start: _t0.Add(3 * time.Second), End: _t0.Add(3 * time.Second), Outcome: tool.OutcomeOK}},
			wantOpen: 0,
		},
		{
			name:     "starts beyond max open evict the oldest",
			opts:     []toolcall.Option{toolcall.WithMaxOpen(2), toolcall.WithClock(func() time.Time { return _t0 })},
			events:   []event.Event{pre("t1", _t0), pre("t2", _t0), pre("t3", _t0)},
			wantOpen: 2,
		},
		{
			name: "starts older than the ttl are evicted",
			opts: []toolcall.Option{
				toolcall.WithTTL(time.Minute),
				toolcall.WithClock(func() time.Time { return _t0.Add(time.Hour) }),
			},
			events:   []event.Event{pre("old", _t0), pre("fresh", _t0.Add(59*time.Minute+30*time.Second))},
			wantOpen: 1,
		},
		{
			name:   "non tool events are ignored",
			events: []event.Event{{Kind: event.KindTurnStart, SessionID: "s1"}, {Kind: event.KindSubagentEnd, SessionID: "s1", AgentID: "a"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			// A fixed clock next to the fixtures; cases may override it.
			opts := append([]toolcall.Option{toolcall.WithClock(func() time.Time { return _t0.Add(time.Minute) })}, tt.opts...)
			tr := toolcall.NewTracker(s, opts...)

			for _, e := range tt.events {
				require.NoError(t, tr.Emit(t.Context(), e))
			}

			assert.Equal(t, tt.want, s.got())
			assert.Equal(t, tt.wantOpen, tr.Open())
		})
	}
}

func TestTrackerConcurrentSessions(t *testing.T) {
	t.Parallel()

	s := &sink{}
	tr := toolcall.NewTracker(s, toolcall.WithClock(func() time.Time { return _t0 }))
	const n = 200

	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			id := "t" + strconv.Itoa(i)
			_ = tr.Emit(t.Context(), pre(id, _t0))
			_ = tr.Emit(t.Context(), post(id, _t0.Add(time.Second), 0))
		})
	}
	wg.Wait()

	assert.Len(t, s.got(), n)
	assert.Zero(t, tr.Open())
}
