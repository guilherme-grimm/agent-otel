package turns_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/turns"
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

// clock is a fake time source tests advance by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(ms int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = at(ms)
}

func partials(s *sink) []agentrun.Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agentrun.Run
	for i := range s.runs {
		if s.runs[i].Partial {
			out = append(out, s.runs[i])
		}
	}
	return out
}

func TestProgressSnapshots(t *testing.T) {
	t.Parallel()

	const minute = 60_000

	tests := []struct {
		name     string
		ticks    []int // clock values (ms) at which Tick runs
		endAt    int   // ms at which the turn ends; 0 keeps it open
		wantSeqs []int
	}{
		{name: "none before the first interval", ticks: []int{4 * minute}},
		{name: "one per interval crossed", ticks: []int{5 * minute, 6 * minute, 10 * minute, 11 * minute}, wantSeqs: []int{1, 2}},
		{name: "a late tick catches up with one snapshot", ticks: []int{17 * minute}, wantSeqs: []int{1}},
		{name: "none after the run ended", ticks: []int{5 * minute, 12 * minute}, endAt: 7 * minute, wantSeqs: []int{1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clk := &clock{now: at(0)}
			s := &sink{}
			corr := turns.New(s, s, s, turns.WithClock(clk.Now), turns.WithPartialInterval(5*time.Minute))
			require.NoError(t, corr.Emit(t.Context(), hook(event.KindTurnStart, 0)))

			for _, ms := range tt.ticks {
				if tt.endAt > 0 && ms > tt.endAt {
					clk.set(tt.endAt)
					require.NoError(t, corr.Emit(t.Context(), hook(event.KindTurnEnd, tt.endAt)))
				}
				clk.set(ms)
				corr.Tick(t.Context())
			}

			got := partials(s)
			seqs := make([]int, 0, len(got))
			for _, p := range got {
				seqs = append(seqs, p.Seq)
				assert.Equal(t, at(0), p.Start, "a snapshot covers the run from its start")
			}
			if len(tt.wantSeqs) == 0 {
				assert.Empty(t, seqs)
			} else {
				assert.Equal(t, tt.wantSeqs, seqs)
			}
		})
	}
}

func TestProgressSnapshotsAreChildrenWithTheirOwnIDs(t *testing.T) {
	t.Parallel()

	clk := &clock{now: at(0)}
	s := &sink{}
	corr := turns.New(s, s, s, turns.WithClock(clk.Now), turns.WithPartialInterval(time.Minute))
	hooks, _ := spikeScenario()
	play(t, corr, hooks[:3]) // turn, Agent tool, subagent running

	// The subagent started at 2.02s: tick past its intervals too.
	clk.set(63_000)
	corr.Tick(t.Context())
	clk.set(123_000)
	corr.Tick(t.Context())

	got := partials(s)
	require.Len(t, got, 4, "turn and subagent, two intervals each")
	s.mu.Lock()
	turnRef, agentRef := s.started[0].Ref, s.started[1].Ref
	s.mu.Unlock()
	ids := map[[8]byte]bool{}
	for _, p := range got {
		assert.Equal(t, turnRef.TraceID, p.Ref.TraceID)
		assert.Contains(t, [][8]byte{turnRef.SpanID, agentRef.SpanID}, [8]byte(p.Ref.ParentID), "a snapshot hangs under its run")
		assert.NotEqual(t, p.Ref.ParentID, p.Ref.SpanID)
		ids[p.Ref.SpanID] = true
	}
	assert.Len(t, ids, 4, "Tempo keeps duplicate span IDs, so every snapshot needs its own")
}

func TestCloseInterruptsEverythingOpen(t *testing.T) {
	t.Parallel()

	s := &sink{}
	corr := newCorrelator(s)
	hooks, _ := spikeScenario()
	play(t, corr, hooks[:4]) // turn, Agent tool, subagent, Glob running

	corr.Close(t.Context())
	corr.Close(t.Context())
	require.NoError(t, corr.Emit(t.Context(), hook(event.KindTurnStart, 9000, func(e *event.Event) { e.TurnID = "p9" })))

	assert.Equal(t, []string{
		"ROOT turn (interrupted)",
		"subagent general-purpose (interrupted) > tool Glob unknown",
		"tool Agent unknown > subagent general-purpose (interrupted)",
		"turn (interrupted) > tool Agent unknown",
	}, s.tree(t), "every open run and tool is closed once; events after Close are ignored")
	assert.Zero(t, corr.Sessions())
}

func TestTickEvictsIdleSessionsWithoutTraffic(t *testing.T) {
	t.Parallel()

	clk := &clock{now: at(0)}
	s := &sink{}
	corr := turns.New(s, s, s, turns.WithClock(clk.Now), turns.WithSessionTTL(time.Hour))
	require.NoError(t, corr.Emit(t.Context(), hook(event.KindTurnStart, 0)))

	clk.set(2 * 3_600_000)
	corr.Tick(t.Context())

	assert.Zero(t, corr.Sessions())
	assert.Equal(t, []string{"ROOT turn (interrupted)"}, s.tree(t))
}

func TestRunStopsWithItsContext(t *testing.T) {
	t.Parallel()

	corr := newCorrelator(&sink{}, turns.WithPartialInterval(time.Millisecond))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		corr.Run(ctx)
		close(done)
	}()
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "Run did not return after its context ended")
	}
}
