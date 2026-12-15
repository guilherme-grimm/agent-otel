package span

type TraceID [16]byte

type ID [8]byte

type Ref struct {
	TraceID  TraceID
	SpanID   ID
	ParentID ID
}

func (r Ref) IsZero() bool {
	return r.TraceID == TraceID{}
}

func (r Ref) IsRoot() bool {
	return !r.IsZero() && r.ParentID == ID{}
}
