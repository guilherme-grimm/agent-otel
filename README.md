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
AGENT_OTEL_PI=1 OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 pi -e ./integrations/pi
```

Off unless `AGENT_OTEL_PI=1`. Standard `OTEL_*` exporter and resource variables apply.
