package turns_test

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/turns"
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

var _t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func at(ms int) time.Time { return _t0.Add(time.Duration(ms) * time.Millisecond) }

// sink records every placed span with a readable name.
type sink struct {
	mu      sync.Mutex
	started []agentrun.Run
	spans   []placed
	runs    []agentrun.Run
	tools   []tool.Call
	calls   []llm.Call
}

type placed struct {
	name string
	ref  span.Ref
}

func (s *sink) RunStarted(_ context.Context, r agentrun.Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = append(s.started, r)
}

func (s *sink) RecordRun(_ context.Context, r agentrun.Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := "turn"
	if r.Kind == agentrun.KindSubagent {
		name = "subagent " + r.AgentType
	}
	if r.Interrupted {
		name += " (interrupted)"
	}
	s.spans = append(s.spans, placed{name: name, ref: r.Ref})
	s.runs = append(s.runs, r)
}

func (s *sink) RecordTool(_ context.Context, c tool.Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, placed{name: "tool " + c.Name + " " + string(c.Outcome), ref: c.Ref})
	s.tools = append(s.tools, c)
}

func (s *sink) RecordCall(_ context.Context, c llm.Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, placed{name: "chat " + c.ResponseID, ref: c.Ref})
	s.calls = append(s.calls, c)
}

// tree renders parent > child edges, sorted, plus a marker for spans outside
// the expected trace. Parents missing from the export are named by ID.
func (s *sink) tree(t *testing.T) []string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make(map[span.ID]string, len(s.spans))
	traces := make(map[span.TraceID]bool)
	for _, p := range s.spans {
		names[p.ref.SpanID] = p.name
		if !p.ref.IsZero() {
			traces[p.ref.TraceID] = true
		}
	}
	var edges []string
	for _, p := range s.spans {
		switch {
		case p.ref.IsZero():
			edges = append(edges, "UNCORRELATED "+p.name)
		case p.ref.IsRoot():
			edges = append(edges, "ROOT "+p.name)
		default:
			parent, ok := names[p.ref.ParentID]
			if !ok {
				parent = fmt.Sprintf("missing(%x)", p.ref.ParentID)
			}
			edges = append(edges, parent+" > "+p.name)
		}
	}
	sort.Strings(edges)
	if len(traces) > 1 {
		edges = append(edges, "MULTIPLE TRACES: "+strconv.Itoa(len(traces)))
	}
	return edges
}

func newCorrelator(s *sink, opts ...turns.Option) *turns.Correlator {
	opts = append([]turns.Option{turns.WithClock(func() time.Time { return at(0) })}, opts...)
	return turns.New(s, s, s, opts...)
}

func hook(kind event.Kind, ms int, mods ...func(*event.Event)) event.Event {
	e := event.Event{Kind: kind, Harness: "claude-code", SessionID: "s1", TurnID: "p1", Time: at(ms)}
	for _, m := range mods {
		m(&e)
	}
	return e
}

func toolUse(id, name string) func(*event.Event) {
	return func(e *event.Event) { e.ToolUseID, e.ToolName = id, name }
}

// bySubagent marks an event as coming from the scenario's only subagent.
func bySubagent(e *event.Event) { e.AgentID, e.AgentType = "a1", "general-purpose" }

func dur(d time.Duration) func(*event.Event) {
	return func(e *event.Event) { e.Duration, e.Measured = d, true }
}

func call(id, agent string, start, end int, results ...llm.ToolResult) llm.Call {
	return llm.Call{
		Provider: llm.ProviderAnthropic, Harness: "claude-code", SessionID: "s1", AgentID: agent,
		ResponseID: id, Start: at(start), End: at(end), ToolResults: results,
	}
}

// step is one delivery: a hook event or a proxied model call.
type step struct {
	hook *event.Event
	call *llm.Call
}

func h(e event.Event) step { return step{hook: &e} }
func c(cl llm.Call) step   { return step{call: &cl} }
func play(t *testing.T, corr *turns.Correlator, steps []step) {
	t.Helper()
	for _, st := range steps {
		if st.hook != nil {
			require.NoError(t, corr.Emit(t.Context(), *st.hook))
		} else {
			corr.RecordCall(t.Context(), *st.call)
		}
	}
}

// spikeScenario replays spike 0001: a turn whose model spawns a subagent
// (Glob + Read), then asks for Bash, which permissions deny.
func spikeScenario() (hooks, calls []step) {
	hooks = []step{
		h(hook(event.KindTurnStart, 0)),
		h(hook(event.KindToolStart, 2000, toolUse("toolu_A", "Agent"))),
		h(hook(event.KindSubagentStart, 2020, bySubagent)),
		h(hook(event.KindToolStart, 3000, toolUse("toolu_G", "Glob"), bySubagent)),
		h(hook(event.KindToolEnd, 3100, toolUse("toolu_G", "Glob"), bySubagent, dur(5*time.Millisecond))),
		h(hook(event.KindToolStart, 3300, toolUse("toolu_R", "Read"), bySubagent)),
		h(hook(event.KindToolEnd, 3400, toolUse("toolu_R", "Read"), bySubagent, dur(4*time.Millisecond))),
		h(hook(event.KindSubagentEnd, 4800, bySubagent)),
		h(hook(event.KindToolEnd, 4850, toolUse("toolu_A", "Agent"), dur(2847*time.Millisecond))),
		h(hook(event.KindToolStart, 5600, toolUse("toolu_B", "Bash"))),
		h(hook(event.KindTurnEnd, 7300)),
	}
	calls = []step{
		c(call("msg_1", "", 50, 1990)),
		c(call("msg_2", "a1", 2100, 2900)),
		c(call("msg_3", "a1", 3450, 4750)),
		c(call("msg_4", "", 4900, 5550, llm.ToolResult{ID: "toolu_A"})),
		c(call("msg_5", "", 5650, 7250, llm.ToolResult{ID: "toolu_B", IsError: true})),
	}
	return hooks, calls
}

var _spikeTree = []string{
	"ROOT turn",
	"subagent general-purpose > chat msg_2",
	"subagent general-purpose > chat msg_3",
	"subagent general-purpose > tool Glob ok",
	"subagent general-purpose > tool Read ok",
	"tool Agent ok > subagent general-purpose",
	"turn > chat msg_1",
	"turn > chat msg_4",
	"turn > chat msg_5",
	"turn > tool Agent ok",
	"turn > tool Bash denied",
}

// chronological interleaves calls into hooks by time; late delivers every
// call only after the hook that follows it, including the last call after
// the turn's Stop.
func interleave(hooks, calls []step, late bool) []step {
	var out []step
	i := 0
	for _, hk := range hooks {
		for i < len(calls) && calls[i].call.End.Before(hk.hook.Time) && !late {
			out = append(out, calls[i])
			i++
		}
		out = append(out, hk)
		for late && i < len(calls) && calls[i].call.End.Before(hk.hook.Time) {
			out = append(out, calls[i])
			i++
		}
	}
	return append(out, calls[i:]...)
}

// withLateDenial is the spike tree when the call reporting Bash's error
// arrives after Stop: Stop already closed the tool as unknown.
func withLateDenial() []string {
	out := append([]string(nil), _spikeTree...)
	out[len(out)-1] = "turn > tool Bash unknown"
	return out
}

func TestSpikeScenarioTree(t *testing.T) {
	t.Parallel()

	hooks, calls := spikeScenario()

	tests := []struct {
		name  string
		steps []step
		want  []string
	}{
		{name: "chronological", steps: interleave(hooks, calls, false), want: _spikeTree},
		{name: "every model call observed late", steps: interleave(hooks, calls, true), want: withLateDenial()},
		{name: "all hooks first, then all calls", steps: append(append([]step(nil), hooks...), calls...), want: withLateDenial()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			corr := newCorrelator(s)

			play(t, corr, tt.steps)

			assert.Equal(t, tt.want, s.tree(t), "placement must not depend on arrival order")
		})
	}
}

func TestDeniedToolClosedByProxyResult(t *testing.T) {
	t.Parallel()

	s := &sink{}
	corr := newCorrelator(s)
	hooks, calls := spikeScenario()

	play(t, corr, interleave(hooks, calls, false))

	var bash tool.Call
	for _, tc := range s.tools {
		if tc.Name == "Bash" {
			bash = tc
		}
	}
	assert.Equal(t, tool.OutcomeDenied, bash.Outcome, "an error result without an end hook is a denial")
	assert.Equal(t, at(5600), bash.Start)
	assert.Equal(t, at(5650), bash.End, "closed when the next request reported its result")
}

func TestDegradedModes(t *testing.T) {
	t.Parallel()

	hooks, calls := spikeScenario()

	tests := []struct {
		name  string
		steps []step
		want  []string
	}{
		{
			name:  "hooks only",
			steps: hooks,
			want: []string{
				"ROOT turn",
				"subagent general-purpose > tool Glob ok",
				"subagent general-purpose > tool Read ok",
				"tool Agent ok > subagent general-purpose",
				"turn > tool Agent ok",
				"turn > tool Bash unknown",
			},
		},
		{
			name:  "proxy only",
			steps: calls,
			want: []string{
				"UNCORRELATED chat msg_1", "UNCORRELATED chat msg_2", "UNCORRELATED chat msg_3",
				"UNCORRELATED chat msg_4", "UNCORRELATED chat msg_5",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			play(t, newCorrelator(s), tt.steps)

			assert.Equal(t, tt.want, s.tree(t))
		})
	}
}

func TestRunLifecycle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		steps []step
		want  []string
	}{
		{
			name: "prompt without stop interrupts the previous turn and links to it",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindTurnStart, 1000, func(e *event.Event) { e.TurnID = "p2" })),
				h(hook(event.KindTurnEnd, 2000, func(e *event.Event) { e.TurnID = "p2" })),
			},
			want: []string{"ROOT turn", "ROOT turn (interrupted)", "MULTIPLE TRACES: 2"},
		},
		{
			name: "session end interrupts open runs",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindToolStart, 10, toolUse("toolu_A", "Agent"))),
				h(hook(event.KindSubagentStart, 20, bySubagent)),
				h(hook(event.KindSessionEnd, 30)),
			},
			want: []string{
				"ROOT turn (interrupted)",
				"tool Agent unknown > subagent general-purpose (interrupted)",
				"turn (interrupted) > tool Agent unknown",
			},
		},
		{
			name: "stop for another turn is ignored",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindTurnEnd, 10, func(e *event.Event) { e.TurnID = "other" })),
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			play(t, newCorrelator(s), tt.steps)

			assert.Equal(t, tt.want, s.tree(t))
		})
	}
}

func TestTurnLinksToPreviousTurn(t *testing.T) {
	t.Parallel()

	s := &sink{}
	play(t, newCorrelator(s), []step{
		h(hook(event.KindTurnStart, 0)),
		h(hook(event.KindTurnEnd, 10)),
		h(hook(event.KindTurnStart, 20, func(e *event.Event) { e.TurnID = "p2" })),
		h(hook(event.KindTurnEnd, 30, func(e *event.Event) { e.TurnID = "p2" })),
	})

	require.Len(t, s.runs, 2)
	assert.Empty(t, s.runs[0].Links)
	assert.Equal(t, []span.Ref{s.runs[0].Ref}, s.runs[1].Links)
	assert.NotEqual(t, s.runs[0].Ref.TraceID, s.runs[1].Ref.TraceID, "one trace per turn")
}

func TestToolMatching(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		opts  []turns.Option
		steps []step
		want  []tool.Call
	}{
		{
			name: "measured call is backdated from the end receipt",
			steps: []step{
				h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))),
				h(hook(event.KindToolEnd, 100, toolUse("t1", ""), dur(5*time.Millisecond))),
			},
			want: []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash", Start: at(95), End: at(100), Outcome: tool.OutcomeOK}},
		},
		{
			name: "permission wait stays outside the span",
			steps: []step{
				h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))),
				h(hook(event.KindToolEnd, 300_000, toolUse("t1", ""), dur(5*time.Millisecond))),
			},
			want: []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash", Start: at(299_995), End: at(300_000), Outcome: tool.OutcomeOK}},
		},
		{
			name: "unmeasured call spans the receipts",
			steps: []step{
				h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))),
				h(hook(event.KindToolEnd, 2000, toolUse("t1", ""))),
			},
			want: []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash", Start: at(0), End: at(2000), Outcome: tool.OutcomeOK}},
		},
		{
			name:  "start older than the tool ttl is not paired",
			opts:  []turns.Option{turns.WithClock(func() time.Time { return at(3_600_000) }), turns.WithToolOptions(turns.WithToolTTL(time.Minute))},
			steps: []step{h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))), h(hook(event.KindToolEnd, 3_600_000, toolUse("t1", "")))},
			want:  []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Start: at(3_600_000), End: at(3_600_000), Outcome: tool.OutcomeOK}},
		},
		{
			name:  "end without start is backdated by the reported duration",
			steps: []step{h(hook(event.KindToolEnd, 1000, toolUse("t1", "Read"), dur(300*time.Millisecond)))},
			want:  []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Read", Start: at(700), End: at(1000), Outcome: tool.OutcomeOK}},
		},
		{
			name: "failure outcome",
			steps: []step{
				h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))),
				h(hook(event.KindToolEnd, 1000, toolUse("t1", ""), func(e *event.Event) { e.Failed = true })),
			},
			want: []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Name: "Bash", Start: at(0), End: at(1000), Outcome: tool.OutcomeError}},
		},
		{
			name: "starts beyond the open cap are forgotten, oldest first",
			opts: []turns.Option{turns.WithToolOptions(turns.WithMaxOpenTools(1))},
			steps: []step{
				h(hook(event.KindToolStart, 0, toolUse("t1", "Bash"))),
				h(hook(event.KindToolStart, 10, toolUse("t2", "Bash"))),
				h(hook(event.KindToolEnd, 1000, toolUse("t1", ""))),
			},
			want: []tool.Call{{Harness: "claude-code", SessionID: "s1", TurnID: "p1", ID: "t1", Start: at(1000), End: at(1000), Outcome: tool.OutcomeOK}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			play(t, newCorrelator(s, tt.opts...), tt.steps)

			for i := range s.tools {
				s.tools[i].Ref = span.Ref{} // placement is covered by the tree tests
			}
			assert.Equal(t, tt.want, s.tools)
		})
	}
}

func TestIdleSessionsAreEvicted(t *testing.T) {
	t.Parallel()

	now := at(0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s := &sink{}
	corr := turns.New(s, s, s, turns.WithClock(clock), turns.WithSessionTTL(time.Hour))

	play(t, corr, []step{h(hook(event.KindTurnStart, 0))})
	require.Equal(t, 1, corr.Sessions())

	mu.Lock()
	now = at(0).Add(2 * time.Hour)
	mu.Unlock()
	play(t, corr, []step{h(event.Event{Kind: event.KindSessionStart, SessionID: "s2", Time: at(0).Add(2 * time.Hour)})})

	assert.Equal(t, 1, corr.Sessions(), "s1 evicted, s2 tracked")
	assert.Equal(t, []string{"ROOT turn (interrupted)"}, s.tree(t))
}

func TestMaxSessions(t *testing.T) {
	t.Parallel()

	s := &sink{}
	corr := newCorrelator(s, turns.WithMaxSessions(3))

	for i := range 10 {
		require.NoError(t, corr.Emit(t.Context(), event.Event{
			Kind: event.KindSessionStart, SessionID: "s" + strconv.Itoa(i), Time: at(i),
		}))
	}

	assert.Equal(t, 3, corr.Sessions())
}

func TestConcurrentSessions(t *testing.T) {
	t.Parallel()

	s := &sink{}
	corr := newCorrelator(s)
	const n = 50

	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			sid := "s" + strconv.Itoa(i)
			mod := func(e *event.Event) { e.SessionID = sid }
			_ = corr.Emit(t.Context(), hook(event.KindTurnStart, 0, mod))
			_ = corr.Emit(t.Context(), hook(event.KindToolStart, 10, mod, toolUse(sid+"-t", "Bash")))
			cl := call(sid+"-m", "", 20, 30)
			cl.SessionID = sid
			corr.RecordCall(t.Context(), cl)
			_ = corr.Emit(t.Context(), hook(event.KindToolEnd, 40, mod, toolUse(sid+"-t", "Bash")))
			_ = corr.Emit(t.Context(), hook(event.KindTurnEnd, 50, mod))
		})
	}
	wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Len(t, s.runs, n)
	assert.Len(t, s.tools, n)
	assert.Len(t, s.calls, n)
	for _, cl := range s.calls {
		assert.False(t, cl.Ref.IsZero(), "every call lands in its session's turn")
	}
}

func TestReviewRegressions(t *testing.T) {
	t.Parallel()

	p2 := func(e *event.Event) { e.TurnID = "p2" }

	tests := []struct {
		name  string
		opts  []turns.Option
		steps []step
		want  []string
	}{
		{
			name: "a call observed after the next turn ended still lands in its own turn",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindTurnEnd, 1000)),
				h(hook(event.KindTurnStart, 2000, p2)),
				h(hook(event.KindTurnEnd, 3000, p2)),
				c(call("msg_late", "", 100, 900)),
			},
			want: []string{"ROOT turn", "ROOT turn", "turn > chat msg_late", "MULTIPLE TRACES: 2"},
		},
		{
			name: "a tool closed by the proxy is not exported again by its late end hook",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindToolStart, 10, toolUse("t1", "Read"))),
				c(call("msg_1", "", 20, 30, llm.ToolResult{ID: "t1"})),
				h(hook(event.KindToolEnd, 40, toolUse("t1", "Read"), dur(5*time.Millisecond))),
				h(hook(event.KindTurnEnd, 50)),
			},
			want: []string{"ROOT turn", "turn > chat msg_1", "turn > tool Read ok"},
		},
		{
			name: "a failed Agent call does not hand its placement to the next subagent",
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindToolStart, 10, toolUse("toolu_A", "Agent"))),
				h(hook(event.KindToolEnd, 20, toolUse("toolu_A", "Agent"), func(e *event.Event) { e.Failed = true })),
				h(hook(event.KindToolStart, 30, toolUse("toolu_B", "Task"))),
				h(hook(event.KindSubagentStart, 40, bySubagent)),
				h(hook(event.KindSubagentEnd, 50, bySubagent)),
				h(hook(event.KindToolEnd, 60, toolUse("toolu_B", "Task"))),
				h(hook(event.KindTurnEnd, 70)),
			},
			want: []string{
				"ROOT turn",
				"tool Task ok > subagent general-purpose",
				"turn > tool Agent error",
				"turn > tool Task ok",
			},
		},
		{
			name: "running subagents beyond the cap are closed as interrupted, oldest first",
			opts: []turns.Option{turns.WithMaxAgents(1)},
			steps: []step{
				h(hook(event.KindTurnStart, 0)),
				h(hook(event.KindSubagentStart, 10, func(e *event.Event) { e.AgentID, e.AgentType = "old", "Explore" })),
				h(hook(event.KindSubagentStart, 20, func(e *event.Event) { e.AgentID, e.AgentType = "new", "Plan" })),
			},
			want: []string{"turn > subagent Explore (interrupted)"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{}
			play(t, newCorrelator(s, tt.opts...), tt.steps)

			got := s.tree(t)
			// The turn root of an open turn is not exported yet; resolve
			// "missing(...)" parents for readability.
			for i, e := range got {
				if strings.HasPrefix(e, "missing(") {
					got[i] = "turn" + e[strings.Index(e, ")")+1:]
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRunStartsAreReportedWhenTheyHappen(t *testing.T) {
	t.Parallel()

	s := &sink{}
	hooks, _ := spikeScenario()

	play(t, newCorrelator(s), hooks[:3]) // turn start, Agent tool start, subagent start

	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.started, 2)
	assert.Equal(t, agentrun.KindTurn, s.started[0].Kind)
	assert.Equal(t, agentrun.KindSubagent, s.started[1].Kind)
	assert.Equal(t, "general-purpose", s.started[1].AgentType)
	assert.True(t, s.started[1].End.IsZero())
	assert.Empty(t, s.runs, "nothing has ended yet")
}
