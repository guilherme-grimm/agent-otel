package otelexport

import (
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
)

const _schemaURL = semconv.SchemaURL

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
