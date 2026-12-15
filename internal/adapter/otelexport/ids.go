package otelexport

import (
	"context"
	"encoding/binary"
	"math/rand/v2"

	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

type refKey struct{}

func startOptions(ctx context.Context, ref span.Ref) (context.Context, []trace.SpanStartOption) {
	if ref.IsZero() {
		return ctx, []trace.SpanStartOption{trace.WithNewRoot()}
	}
	ctx = context.WithValue(ctx, refKey{}, ref)
	if ref.IsRoot() {
		return ctx, []trace.SpanStartOption{trace.WithNewRoot()}
	}
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID(ref.TraceID),
		SpanID:     trace.SpanID(ref.ParentID),
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	return trace.ContextWithRemoteSpanContext(ctx, parent), nil
}

func toSpanContext(ref span.Ref) trace.SpanContext {
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID(ref.TraceID),
		SpanID:     trace.SpanID(ref.SpanID),
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
}

type refIDs struct{}

func (refIDs) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	if ref, ok := ctx.Value(refKey{}).(span.Ref); ok && !ref.IsZero() {
		return trace.TraceID(ref.TraceID), trace.SpanID(ref.SpanID)
	}
	var tid trace.TraceID
	binary.BigEndian.PutUint64(tid[:8], nonZero())
	binary.BigEndian.PutUint64(tid[8:], rand.Uint64()) //nolint:gosec // trace IDs need uniqueness, not secrecy
	return tid, randomSpanID()
}

func (refIDs) NewSpanID(ctx context.Context, traceID trace.TraceID) trace.SpanID {
	if ref, ok := ctx.Value(refKey{}).(span.Ref); ok && trace.TraceID(ref.TraceID) == traceID {
		return trace.SpanID(ref.SpanID)
	}
	return randomSpanID()
}

func randomSpanID() trace.SpanID {
	var sid trace.SpanID
	binary.BigEndian.PutUint64(sid[:], nonZero())
	return sid
}

func nonZero() uint64 {
	for {
		if v := rand.Uint64(); v != 0 { //nolint:gosec // span IDs need uniqueness, not secrecy
			return v
		}
	}
}
