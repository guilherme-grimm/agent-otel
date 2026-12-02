// Package otelexport exports normalized agent telemetry with the
// OpenTelemetry SDK.
package otelexport

import (
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
)

// The semantic conventions are pinned here and only here. GenAI conventions
// are experimental; in otel-go v1.47 the v1.42+ packages ship without them,
// so bump deliberately and re-check every gen_ai.* key in use.
const _schemaURL = semconv.SchemaURL

// Attributes with no semconv equivalent use the agent.* namespace.
const (
	attrHarnessName    = attribute.Key("agent.harness.name")
	attrHarnessVersion = attribute.Key("agent.harness.version")
	attrToolUseIDs     = attribute.Key("agent.tool_use.ids")
	attrToolUseNames   = attribute.Key("agent.tool_use.names")
	attrTurnID         = attribute.Key("agent.turn.id")
	attrRunKind        = attribute.Key("agent.run.kind")
	attrRunInterrupted = attribute.Key("agent.run.interrupted")
	attrToolOutcome    = attribute.Key("agent.tool.outcome")
	attrPartial        = attribute.Key("agent.span.partial")
	attrPartialSeq     = attribute.Key("agent.span.partial.seq")
)
