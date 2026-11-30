package otelexport_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

// A head sampler from the environment would drop turn roots while their
// children, exported under synthetic sampled parents, survive: rootless
// trees. Sampling is pinned on regardless of OTEL_TRACES_SAMPLER. Not
// parallel: t.Setenv forbids it.
func TestEnvironmentSamplerCannotSplitTurnTrees(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "parentbased_traceidratio")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0")

	exp := &recordingExporter{}
	tr := otelexport.NewTracing(exp, otelexport.WithSyncExport())

	root := span.Ref{TraceID: _trace, SpanID: _root}
	otelexport.NewRunRecorder(tr, nil).RecordRun(t.Context(), agentrun.Run{
		Kind: agentrun.KindTurn, Ref: root, Harness: "claude-code", Start: _start, End: _start,
	})
	otelexport.NewToolRecorder(tr, nil).RecordTool(t.Context(), tool.Call{
		Ref:     span.Ref{TraceID: _trace, SpanID: _child, ParentID: _root},
		Harness: "claude-code", ID: "t", Start: _start, End: _start, Outcome: tool.OutcomeOK,
	})

	spans := exp.got()
	require.Len(t, spans, 2, "root and child are both exported")
	assert.True(t, spans[0].SpanContext().IsSampled())
}
