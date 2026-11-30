package turns

import (
	"crypto/sha256"
	"strings"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

// Deterministic IDs: every span's ID is derived from identifiers both
// ingestion paths know, so spans can be exported the moment they end, in
// any order, and still assemble into one tree.

func traceID(parts ...string) span.TraceID {
	var t span.TraceID
	h := digest(parts)
	copy(t[:], h[:])
	return t
}

func spanID(parts ...string) span.ID {
	var s span.ID
	h := digest(parts)
	copy(s[:], h[:])
	return s
}

func digest(parts []string) [32]byte {
	return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
}

func turnTrace(session, turn string) span.TraceID { return traceID("turn", session, turn) }
func turnSpan(session, turn string) span.ID       { return spanID("turn", session, turn) }
func agentSpan(session, agent string) span.ID     { return spanID("agent", session, agent) }
func toolSpan(toolUseID string) span.ID           { return spanID("tool", toolUseID) }
