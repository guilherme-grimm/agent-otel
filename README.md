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

## Claude Code

Claude Code exports the dashboards' span shape natively. In `~/.claude/settings.json`:

```json
{
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": "1",
    "OTEL_TRACES_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost:4318"
  }
}
```

New sessions pick it up. Prompts are redacted by default, and the collector drops the account's email and ids.

## T3 Code

Claude threads use the settings above. OpenCode threads start their own server, so `opencode service set env` does not
reach them: set `OTEL_EXPORTER_OTLP_ENDPOINT` under the OpenCode provider's environment variables in T3's settings.

## Session titles

`integrations/sessions/sessions.py` publishes each recent session's title and source (`t3`, `cli`, or a name you give a
directory) so the dashboard shows those instead of bare ids. It needs only Python 3, reads the local state of T3 Code,
opencode and Claude Code read-only, and pushes once per call, so run it on a timer of a few minutes at most:

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 python3 integrations/sessions/sessions.py factory=$HOME/work
```

Titles go to Prometheus as labels, so anyone who can open Grafana can read them.

## Querying long turns

Tempo splits a long trace over several blocks, and a plain TraceQL search returns the matches of only one of them. Table
queries therefore use `| by(span:id)`, which returns every span.
