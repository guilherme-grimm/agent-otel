// Package turns assembles hook and proxy telemetry into one trace per user
// turn: the turn is the root invoke_agent span, model calls and tool calls
// are its children, and each subagent is an invoke_agent span under the tool
// call that spawned it, with its own model and tool calls inside.
package turns

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

const (
	_defaultSessionTTL = 24 * time.Hour
	_defaultMaxSession = 10_000
	// _agentGrace keeps an ended subagent's placement for late model calls.
	_agentGrace = 10 * time.Minute
	// _defaultMaxAgents caps running subagents per session.
	_defaultMaxAgents = 1000
	// _recentTurns is how many closed turns per session still accept late
	// model calls (proxy observation is asynchronous).
	_recentTurns = 8
	_sweepEvery  = time.Minute
)

// _spawnTools are tool names that start a subagent.
var _spawnTools = map[string]bool{"Agent": true, "Task": true}

// Option configures a Correlator.
type Option func(*Correlator)

// WithClock replaces time.Now. For tests.
func WithClock(now func() time.Time) Option { return func(c *Correlator) { c.now = now } }

// WithSessionTTL sets how long an idle session's state is kept.
func WithSessionTTL(d time.Duration) Option { return func(c *Correlator) { c.sessionTTL = d } }

// WithMaxSessions caps tracked sessions; the least recently seen go first.
func WithMaxSessions(n int) Option { return func(c *Correlator) { c.maxSessions = n } }

// WithPartialInterval enables progress snapshots of open turns and
// subagents every d (0 disables them).
func WithPartialInterval(d time.Duration) Option { return func(c *Correlator) { c.partialEvery = d } }

// WithMaxAgents caps running subagents per session; the oldest are closed
// as interrupted.
func WithMaxAgents(n int) Option { return func(c *Correlator) { c.maxAgents = n } }

// WithToolOptions configures the embedded tool start/end matcher.
func WithToolOptions(opts ...ToolOption) Option {
	return func(c *Correlator) { c.toolOpts = append(c.toolOpts, opts...) }
}

// Correlator is an event.Sink for hook events and an llm.Recorder for proxy
// calls. It places every span in its turn's trace and forwards it.
type Correlator struct {
	calls llm.Recorder
	tools tool.Recorder
	runs  agentrun.Recorder

	now          func() time.Time
	sessionTTL   time.Duration
	maxSessions  int
	maxAgents    int
	partialEvery time.Duration
	toolOpts     []ToolOption

	mu        sync.Mutex
	sessions  map[string]*session
	open      *toolMatcher
	lastSweep time.Time
	closed    bool
}

type session struct {
	id       string
	harness  string
	lastSeen time.Time
	turn     *openRun
	prevTurn span.Ref
	// recent are the last closed turns, newest last, kept so model calls
	// observed after their turn's Stop still land in it.
	recent []closedRun
	agents map[string]*agentState
	// spawns are Agent tool calls waiting for their SubagentStart, FIFO.
	spawns []spawn
}

type spawn struct {
	toolUseID string
	ref       span.Ref
}

type openRun struct {
	ref    span.Ref
	turnID string
	start  time.Time
	links  []span.Ref
	// partials counts progress snapshots exported so far.
	partials int
}

type closedRun struct {
	openRun
	end time.Time
}

type agentState struct {
	run   openRun
	typ   string
	ended time.Time // zero while running
}

var (
	_ event.Sink   = (*Correlator)(nil)
	_ llm.Recorder = (*Correlator)(nil)
)

// New returns a Correlator forwarding placed spans to the recorders.
func New(calls llm.Recorder, tools tool.Recorder, runs agentrun.Recorder, opts ...Option) *Correlator {
	c := &Correlator{
		calls:       calls,
		tools:       tools,
		runs:        runs,
		now:         time.Now,
		sessionTTL:  _defaultSessionTTL,
		maxSessions: _defaultMaxSession,
		maxAgents:   _defaultMaxAgents,
		sessions:    make(map[string]*session),
	}
	for _, opt := range opts {
		opt(c)
	}
	c.open = newToolMatcher(c.now, c.toolOpts...)
	return c
}

// output collects what to record once the lock is released.
type output struct {
	started []agentrun.Run
	runs    []agentrun.Run
	tools   []tool.Call
	calls   []llm.Call
}

func (c *Correlator) flush(ctx context.Context, out output) {
	for i := range out.started {
		c.runs.RunStarted(ctx, out.started[i])
	}
	for i := range out.runs {
		c.runs.RecordRun(ctx, out.runs[i])
	}
	for i := range out.tools {
		c.tools.RecordTool(ctx, out.tools[i])
	}
	for i := range out.calls {
		c.calls.RecordCall(ctx, out.calls[i])
	}
}

// Run ticks until ctx ends: it evicts idle sessions without waiting for
// traffic and, when enabled, exports progress snapshots of open runs.
func (c *Correlator) Run(ctx context.Context) {
	every := _sweepEvery
	if c.partialEvery > 0 {
		every = min(every, c.partialEvery)
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Tick(ctx)
		}
	}
}

// Tick evicts idle sessions and exports due progress snapshots.
func (c *Correlator) Tick(ctx context.Context) {
	c.mu.Lock()
	var out output
	if !c.closed {
		c.lastSweep = time.Time{} // force
		c.sweepLocked(&out)
		if c.partialEvery > 0 {
			c.snapshotLocked(&out)
		}
	}
	c.mu.Unlock()
	c.flush(ctx, out)
}

// Close ends every open turn, subagent and tool as interrupted, so nothing
// is left without its root span at shutdown. Later events are ignored.
func (c *Correlator) Close(ctx context.Context) {
	c.mu.Lock()
	var out output
	if !c.closed {
		c.closed = true
		now := c.now()
		for id, s := range c.sessions {
			c.closeSessionLocked(s, now, &out)
			delete(c.sessions, id)
		}
	}
	c.mu.Unlock()
	c.flush(ctx, out)
}

// snapshotLocked exports a progress span for each run that crossed its next
// interval since the last one.
func (c *Correlator) snapshotLocked(out *output) {
	now := c.now()
	due := func(r *openRun) bool {
		return now.Sub(r.start) >= c.partialEvery*time.Duration(r.partials+1)
	}
	for _, s := range c.sessions {
		if s.turn != nil && due(s.turn) {
			s.turn.partials++
			out.runs = append(out.runs, partialRun(agentrun.Run{
				Kind: agentrun.KindTurn, Ref: s.turn.ref, Harness: s.harness, SessionID: s.id,
				TurnID: s.turn.turnID, Start: s.turn.start,
			}, s.turn.partials, now))
		}
		for id, a := range s.agents {
			if a.ended.IsZero() && due(&a.run) {
				a.run.partials++
				out.runs = append(out.runs, partialRun(agentRun(s, id, a, now, false), a.run.partials, now))
			}
		}
	}
}

// partialRun turns a run into its seq-th progress snapshot: a child span of
// the run with its own deterministic ID.
func partialRun(r agentrun.Run, seq int, now time.Time) agentrun.Run {
	r.Ref = span.Ref{
		TraceID:  r.Ref.TraceID,
		SpanID:   spanID("partial", string(r.Ref.SpanID[:]), strconv.Itoa(seq)),
		ParentID: r.Ref.SpanID,
	}
	r.End, r.Partial, r.Seq, r.Links = now, true, seq, nil
	return r
}

// Emit implements event.Sink.
func (c *Correlator) Emit(ctx context.Context, e event.Event) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	var out output
	c.sweepLocked(&out)
	s := c.sessionLocked(e.SessionID, e.Harness, e.Time, &out)
	switch e.Kind {
	case event.KindTurnStart:
		c.turnStartLocked(s, e, &out)
	case event.KindTurnEnd:
		c.turnEndLocked(s, e, &out)
	case event.KindSubagentStart:
		c.subagentStartLocked(s, e, &out)
	case event.KindSubagentEnd:
		c.subagentEndLocked(s, e, &out)
	case event.KindToolStart:
		if _spawnTools[e.ToolName] {
			s.spawns = append(s.spawns, spawn{toolUseID: e.ToolUseID, ref: c.toolRefLocked(s, e.ToolUseID, e.TurnID, e.AgentID)})
		}
		c.open.start(e)
	case event.KindToolEnd:
		if call, ok := c.open.end(e); ok {
			c.emitToolLocked(s, call, &out)
		}
	case event.KindSessionEnd:
		c.closeSessionLocked(s, e.Time, &out)
		delete(c.sessions, s.id)
	case event.KindSessionStart:
	}
	c.mu.Unlock()
	c.flush(ctx, out)
	return nil
}

// RecordCall implements llm.Recorder: it places a proxied model call and
// closes tools the call reports as failed that never sent an end hook (a
// tool denied by permissions only shows up as an error tool_result).
func (c *Correlator) RecordCall(ctx context.Context, call llm.Call) {
	c.mu.Lock()
	var out output
	c.sweepLocked(&out)
	if s, ok := c.sessions[call.SessionID]; ok && call.SessionID != "" {
		s.lastSeen = c.now()
		call.Ref = c.callRefLocked(s, call)
		for _, tr := range call.ToolResults {
			if t, ok := c.open.close(tr.ID, call.Start, outcomeOf(tr)); ok {
				c.emitToolLocked(s, t, &out)
			}
		}
	}
	out.calls = append(out.calls, call)
	c.mu.Unlock()
	c.flush(ctx, out)
}

// emitToolLocked places a finished tool call and forgets it as a spawn: an
// Agent call that ended without starting a subagent must not hand its
// placement to the next subagent.
func (c *Correlator) emitToolLocked(s *session, call tool.Call, out *output) {
	call.Ref = c.toolRefLocked(s, call.ID, call.TurnID, call.AgentID)
	out.tools = append(out.tools, call)
	s.spawns = slices.DeleteFunc(s.spawns, func(sp spawn) bool { return sp.toolUseID == call.ID })
}

// outcomeOf classifies a tool closed by a later request's result. Such a
// tool never sent an end hook; execution failures do (PostToolUseFailure),
// so an error result here means the tool was denied, not run.
func outcomeOf(tr llm.ToolResult) tool.Outcome {
	if tr.IsError {
		return tool.OutcomeDenied
	}
	return tool.OutcomeOK
}

func (c *Correlator) sessionLocked(id, harness string, at time.Time, out *output) *session {
	s, ok := c.sessions[id]
	if !ok {
		s = &session{id: id, agents: make(map[string]*agentState)}
		c.sessions[id] = s
		c.evictOverflowLocked(s, out)
	}
	if harness != "" {
		s.harness = harness
	}
	s.lastSeen = at
	return s
}

func (c *Correlator) turnStartLocked(s *session, e event.Event, out *output) {
	if s.turn != nil {
		// A new prompt without a Stop: the previous turn was abandoned.
		out.runs = append(out.runs, c.endTurnLocked(s, e.Time, true, out))
	}
	key := e.TurnID
	if key == "" {
		key = "t" + strconv.FormatInt(e.Time.UnixNano(), 10)
	}
	r := &openRun{
		ref:    span.Ref{TraceID: turnTrace(s.id, key), SpanID: turnSpan(s.id, key)},
		turnID: e.TurnID,
		start:  e.Time,
	}
	if !s.prevTurn.IsZero() {
		r.links = []span.Ref{s.prevTurn}
	}
	s.turn = r
	out.started = append(out.started, agentrun.Run{
		Kind: agentrun.KindTurn, Ref: r.ref, Harness: s.harness, SessionID: s.id, TurnID: r.turnID,
		Start: r.start, Links: r.links,
	})
}

func (c *Correlator) turnEndLocked(s *session, e event.Event, out *output) {
	if s.turn == nil || (e.TurnID != "" && s.turn.turnID != "" && e.TurnID != s.turn.turnID) {
		return
	}
	out.runs = append(out.runs, c.endTurnLocked(s, e.Time, false, out))
}

// endTurnLocked closes the open turn, and tools still open in it.
func (c *Correlator) endTurnLocked(s *session, at time.Time, interrupted bool, out *output) agentrun.Run {
	t := s.turn
	closedTools := c.open.closeTurn(s.id, t.turnID, at)
	for i := range closedTools {
		c.emitToolLocked(s, closedTools[i], out)
	}
	s.prevTurn = t.ref
	s.recent = append(s.recent, closedRun{openRun: *t, end: at})
	if len(s.recent) > _recentTurns {
		s.recent = s.recent[len(s.recent)-_recentTurns:]
	}
	s.turn = nil
	s.spawns = nil
	return agentrun.Run{
		Kind: agentrun.KindTurn, Ref: t.ref, Harness: s.harness, SessionID: s.id, TurnID: t.turnID,
		Start: t.start, End: at, Interrupted: interrupted, Links: t.links,
	}
}

func (c *Correlator) subagentStartLocked(s *session, e event.Event, out *output) {
	c.capAgentsLocked(s, e.Time, out)
	ref := span.Ref{SpanID: agentSpan(s.id, e.AgentID)}
	switch {
	case len(s.spawns) > 0:
		parent := s.spawns[0].ref
		s.spawns = s.spawns[1:]
		ref.TraceID, ref.ParentID = parent.TraceID, parent.SpanID
	case s.turn != nil:
		ref.TraceID, ref.ParentID = s.turn.ref.TraceID, s.turn.ref.SpanID
	case e.TurnID != "":
		ref.TraceID, ref.ParentID = turnTrace(s.id, e.TurnID), turnSpan(s.id, e.TurnID)
	default:
		ref.TraceID = traceID("agent", s.id, e.AgentID) // orphan: its own trace
	}
	a := &agentState{
		run: openRun{ref: ref, turnID: e.TurnID, start: e.Time},
		typ: e.AgentType,
	}
	s.agents[e.AgentID] = a
	started := agentRun(s, e.AgentID, a, time.Time{}, false)
	out.started = append(out.started, started)
}

// capAgentsLocked closes the oldest running subagents beyond the cap.
func (c *Correlator) capAgentsLocked(s *session, at time.Time, out *output) {
	for {
		var oldestID string
		var oldest *agentState
		running := 0
		for id, a := range s.agents {
			if !a.ended.IsZero() {
				continue
			}
			running++
			if oldest == nil || a.run.start.Before(oldest.run.start) {
				oldestID, oldest = id, a
			}
		}
		if running < c.maxAgents || oldest == nil {
			return
		}
		oldest.ended = at
		out.runs = append(out.runs, agentRun(s, oldestID, oldest, at, true))
	}
}

func (c *Correlator) subagentEndLocked(s *session, e event.Event, out *output) {
	a, ok := s.agents[e.AgentID]
	if !ok || !a.ended.IsZero() {
		return
	}
	a.ended = e.Time
	out.runs = append(out.runs, agentRun(s, e.AgentID, a, e.Time, false))
}

func agentRun(s *session, id string, a *agentState, at time.Time, interrupted bool) agentrun.Run {
	return agentrun.Run{
		Kind: agentrun.KindSubagent, Ref: a.run.ref, Harness: s.harness, SessionID: s.id,
		TurnID: a.run.turnID, AgentID: id, AgentType: a.typ,
		Start: a.run.start, End: at, Interrupted: interrupted,
	}
}

// toolRefLocked places a tool call under the agent that ran it: a known
// subagent, else the turn it belongs to.
func (c *Correlator) toolRefLocked(s *session, toolUseID, turnID, agentID string) span.Ref {
	ref := span.Ref{SpanID: toolSpan(toolUseID)}
	if a, ok := s.agents[agentID]; ok && agentID != "" {
		ref.TraceID, ref.ParentID = a.run.ref.TraceID, a.run.ref.SpanID
		return ref
	}
	switch {
	case turnID != "":
		ref.TraceID, ref.ParentID = turnTrace(s.id, turnID), turnSpan(s.id, turnID)
	case s.turn != nil:
		ref.TraceID, ref.ParentID = s.turn.ref.TraceID, s.turn.ref.SpanID
	default:
		return span.Ref{}
	}
	return ref
}

// callRefLocked places a model call under its subagent, else the session's
// open turn. Calls outside any turn stay uncorrelated roots.
func (c *Correlator) callRefLocked(s *session, call llm.Call) span.Ref {
	id := call.ResponseID
	if id == "" {
		id = s.id + "@" + strconv.FormatInt(call.Start.UnixNano(), 10)
	}
	ref := span.Ref{SpanID: spanID("llm", id)}
	if a, ok := s.agents[call.AgentID]; ok && call.AgentID != "" {
		ref.TraceID, ref.ParentID = a.run.ref.TraceID, a.run.ref.SpanID
		return ref
	}
	// Proxy observation is asynchronous: a turn's last call can arrive
	// after its Stop, so place calls by when they started.
	if s.turn != nil && !call.Start.Before(s.turn.start) {
		ref.TraceID, ref.ParentID = s.turn.ref.TraceID, s.turn.ref.SpanID
		return ref
	}
	for i := range slices.Backward(s.recent) {
		r := &s.recent[i]
		if !call.Start.Before(r.start) && !call.Start.After(r.end) {
			ref.TraceID, ref.ParentID = r.ref.TraceID, r.ref.SpanID
			return ref
		}
	}
	return span.Ref{}
}

func (c *Correlator) closeSessionLocked(s *session, at time.Time, out *output) {
	for id, a := range s.agents {
		if a.ended.IsZero() {
			out.runs = append(out.runs, agentRun(s, id, a, at, true))
		}
	}
	if s.turn != nil {
		out.runs = append(out.runs, c.endTurnLocked(s, at, true, out))
	}
}

// sweepLocked evicts idle sessions (closing their open runs as
// interrupted) and forgets subagents that ended a while ago.
func (c *Correlator) sweepLocked(out *output) {
	now := c.now()
	if now.Sub(c.lastSweep) < _sweepEvery && len(c.sessions) <= c.maxSessions {
		return
	}
	c.lastSweep = now
	for id, s := range c.sessions {
		if now.Sub(s.lastSeen) > c.sessionTTL {
			c.closeSessionLocked(s, now, out)
			delete(c.sessions, id)
			continue
		}
		for aid, a := range s.agents {
			if !a.ended.IsZero() && now.Sub(a.ended) > _agentGrace {
				delete(s.agents, aid)
			}
		}
	}
	c.evictOverflowLocked(nil, out)
}

// evictOverflowLocked drops the least recently seen sessions beyond the
// cap, never keep (the session being created).
func (c *Correlator) evictOverflowLocked(keep *session, out *output) {
	for len(c.sessions) > c.maxSessions {
		var oldest *session
		for _, s := range c.sessions {
			if s != keep && (oldest == nil || s.lastSeen.Before(oldest.lastSeen)) {
				oldest = s
			}
		}
		if oldest == nil {
			return
		}
		c.closeSessionLocked(oldest, c.now(), out)
		delete(c.sessions, oldest.id)
	}
}

// Sessions reports how many sessions are tracked.
func (c *Correlator) Sessions() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions)
}
