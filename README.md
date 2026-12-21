# agent-otel

OpenTelemetry for AI agents: a Go sidecar that turns agent harnesses into
traces, metrics and logs.

> Status: clean slate. The previous implementation is tagged `archive/v0`.

```sh
make ci
```

## Pi

`integrations/pi` is a Pi extension that exports each run as an OTLP trace
(`invoke_agent pi` → `chat {model}` / `execute_tool {tool}`, `gen_ai.*` attributes).

```sh
cd integrations/pi && npm ci
pi -e ./integrations/pi        # or add the directory to "extensions" in ~/.pi/agent/settings.json
/agent-otel on                 # persisted in ~/.pi/agent/agent-otel-pi.json; /agent-otel off, /agent-otel status
```

Off by default. `AGENT_OTEL_PI=1` or `0` overrides the saved state. Standard `OTEL_*`
exporter and resource variables apply (default endpoint `http://localhost:4318`).
It never breaks Pi: a missing install, an unreachable collector or an internal error
are dropped silently, and shutdown waits at most 2s for the last export.

## opencode

opencode v2 exports its own traces, so there is nothing to install. Point its background server at the collector:

```sh
opencode service set env OTEL_EXPORTER_OTLP_ENDPOINT http://localhost:4318
opencode service restart
```

`deploy/otelcol.yaml` renames its spans to the same shape as Pi's (`invoke_agent opencode` → `chat {model}` /
`execute_tool {tool}`) and drops the rest: opencode's internals, which include shell commands, and logs below warning.
Commands the agent runs inherit the variable, so an instrumented test suite will export here too.
