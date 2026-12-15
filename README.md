# agent-otel

OpenTelemetry for AI agents. A small Go sidecar that turns any agent harness
into traces, metrics and logs for your LGTM stack — bring your own harness.

> Status: early.

## Quick start

```sh
make up                                  # sidecar on :4820, Grafana on :3000
make build && ./bin/agent-otel setup claude-code
claude                                   # use Claude Code as usual
open http://localhost:3000               # Explore → Tempo / Prometheus
```

`setup claude-code` points Claude Code at the proxy (`ANTHROPIC_BASE_URL`) and
registers `agent-otel hook` for the lifecycle hooks. It edits settings
surgically, is idempotent, backs the file up first, and checks the sidecar is
reachable.

| Flag | Default | |
|---|---|---|
| `--scope` | `user` | `user` (`~/.claude/settings.json`), `project` (`.claude/settings.json`), `local` (`.claude/settings.local.json`) |
| `--uninstall` | | remove exactly what setup added |
| `--no-proxy` | | hooks only; leave `ANTHROPIC_BASE_URL` alone |
| `--force` | | replace an existing `ANTHROPIC_BASE_URL` (then set `AGENT_OTEL_ANTHROPIC_UPSTREAM` to it) |
| `--dry-run` | | print the changes without writing |

The hook client never prints and always exits 0 within
`AGENT_OTEL_HOOK_TIMEOUT`, so a stopped sidecar never blocks the agent.

Without Docker, run the binary against your own collector:
`AGENT_OTEL_OTLP_ENDPOINT=http://collector:4318 ./bin/agent-otel serve`.
Don't head-sample: turn traces would split. Sample in the collector.

## Configuration

Read once at startup from the environment; changing anything means a restart.

| Variable | Default | |
|---|---|---|
| `AGENT_OTEL_LISTEN_ADDR` | `127.0.0.1:4820` | sidecar HTTP address |
| `AGENT_OTEL_OTLP_ENDPOINT` | `http://localhost:4318` | OTLP/HTTP destination |
| `AGENT_OTEL_ANTHROPIC_UPSTREAM` | `https://api.anthropic.com` | where `/anthropic/*` is forwarded |
| `AGENT_OTEL_HOOK_ENDPOINT` | `http://127.0.0.1:4820` | where `agent-otel hook` posts (client side) |
| `AGENT_OTEL_HOOK_TIMEOUT` | `100ms` | hook client budget per event (client side) |
| `AGENT_OTEL_LOG_LEVEL` | `info` | `debug` logs a summary of every proxied exchange |
| `AGENT_OTEL_FEATURE_PROXY` | `true` | LLM API proxy ingestor |
| `AGENT_OTEL_FEATURE_HOOKS` | `true` | harness hook ingestor |
| `AGENT_OTEL_FEATURE_CONTENT_CAPTURE` | `false` | export prompts / tool I/O as logs |
| `AGENT_OTEL_FEATURE_PARTIAL_SPANS` | `true` | flush long-running spans periodically |
| `AGENT_OTEL_PARTIAL_SPAN_INTERVAL` | `5m` | partial span flush interval |
| `AGENT_OTEL_SHUTDOWN_TIMEOUT` | `10s` | graceful shutdown budget |

## Telemetry

Each model call becomes a `chat {model}` client span following the OTel GenAI
semantic conventions (pinned to **v1.41.0**, see
`internal/adapter/otelexport/semconv.go`): model, response id, finish reasons,
token usage incl. cache and reasoning tokens, time to first chunk,
`session.id`, and `gen_ai.agent.id` for subagents. Each harness is its own
`service.name` (e.g. `claude-code`). Prompt and completion content is never
exported.

Each tool call becomes an `execute_tool {tool}` span (`gen_ai.tool.name`,
`gen_ai.tool.call.id`, `gen_ai.agent.id`/`gen_ai.agent.name` for subagents,
`agent.turn.id`). Its duration is the harness-measured one: hook receipt
times include ~100ms of hook process overhead per call.

Turns tie it together: each user turn is one trace rooted at an
`invoke_agent claude-code` span, with model calls and tool calls as children
and each subagent as an `invoke_agent {type}` span under the tool call that
spawned it. Consecutive turns of a session are linked.

```
invoke_agent claude-code               8.4s
  chat claude-haiku-5-5                1.8s   in=29505 out=388
  execute_tool Agent                   3.2s
    invoke_agent general-purpose       3.2s
      chat claude-haiku-5-5            1.3s
      execute_tool Glob                7ms
      execute_tool Read                4ms
      chat claude-haiku-5-5            1.7s
  chat claude-haiku-5-5                0.7s
  execute_tool Bash                    56ms   error (denied)
  chat claude-haiku-5-5                2.5s
```

Long turns stay visible: every `AGENT_OTEL_PARTIAL_SPAN_INTERVAL` (5m) an
open turn or subagent gets a `progress {agent}` child span covering start→now
(`agent.span.partial=true`), and on shutdown every open run is closed as
`interrupted` instead of leaving its children without a root.

### Metrics

Exported over OTLP alongside the spans, with exemplars pointing at the span
behind each measurement. Labels are a closed, low-cardinality set (the harness
is `service.name`; session, turn and tool ids never become labels).

| Metric | Type | Labels |
|---|---|---|
| `gen_ai.client.token.usage` | histogram `{token}` | `gen_ai.token.type` (input incl. cache, output), model |
| `gen_ai.client.operation.duration` | histogram `s` | model, `error.type` on failure |
| `gen_ai.client.operation.time_to_first_chunk` | histogram `s` | model |
| `agent.llm.cache.tokens` | counter | `agent.cache.op` = read, creation |
| `agent.llm.reasoning.tokens` | counter | model |
| `agent.turns` / `agent.turn.duration` | counter / histogram `s` | `agent.outcome` = completed, interrupted |
| `agent.subagent.runs` / `agent.subagent.duration` | counter / histogram `s` | `gen_ai.agent.name`, `agent.outcome` |
| `agent.llm.errors` | counter | `error.type`, model |
| `agent.subagent.spawns` | counter (at spawn) | `gen_ai.agent.name` |
| `agent.tool.calls` / `agent.tool.duration` | counter / histogram `s` | `gen_ai.tool.name`, `agent.outcome` = ok, error, denied, unknown |
| `agent.tool.denials` | counter | `gen_ai.tool.name` |

## Development

```sh
make help   # all targets
make ci     # tidy check, lint, race tests, govulncheck, build
```

Conventions:

- Hexagonal layout; layer boundaries are enforced by `depguard`.
- Tests live in `package foo_test`, are table-driven, and use testify
  `require`/`assert`. Internal tests must be `*_internal_test.go` and say why.

## Renaming

The name is not final. `make rename NAME=new-name` rewrites the product name,
binary, env prefix and module path everywhere.
