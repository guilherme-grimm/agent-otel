// Package span defines where a unit of work sits in a trace, independent of
// any tracing SDK.
package span

// TraceID identifies a trace; 16 bytes, as in W3C trace context.
type TraceID [16]byte

// ID identifies a span within a trace; 8 bytes, as in W3C trace context.
type ID [8]byte

// Ref places a span in a trace. The zero Ref means "not correlated": the
// exporter then starts a new root span with fresh IDs.
type Ref struct {
	TraceID TraceID
	SpanID  ID
	// ParentID is zero for a trace's root span.
	ParentID ID
}

// IsZero reports whether r carries no placement.
func (r Ref) IsZero() bool {
	return r.TraceID == TraceID{}
}

// IsRoot reports whether r is a trace root.
func (r Ref) IsRoot() bool {
	return !r.IsZero() && r.ParentID == ID{}
}
