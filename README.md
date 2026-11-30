# agent-otel

OpenTelemetry for AI agents. A small Go sidecar that turns any agent harness
into traces, metrics and logs for your LGTM stack — bring your own harness.

> Status: early scaffolding. See [ADR 0001](docs/adr/0001-architecture.md).

## Quick start

```sh
make build
./bin/agent-otel serve
curl localhost:4820/healthz

# point Claude Code at the proxy
ANTHROPIC_BASE_URL=http://127.0.0.1:4820/anthropic claude
```

## Configuration

Read once at startup from the environment; changing anything means a restart.

| Variable | Default | |
|---|---|---|
| `AGENT_OTEL_LISTEN_ADDR` | `127.0.0.1:4820` | sidecar HTTP address |
| `AGENT_OTEL_OTLP_ENDPOINT` | `http://localhost:4318` | OTLP/HTTP destination |
| `AGENT_OTEL_ANTHROPIC_UPSTREAM` | `https://api.anthropic.com` | where `/anthropic/*` is forwarded |
| `AGENT_OTEL_LOG_LEVEL` | `info` | `debug` logs a summary of every proxied exchange |
| `AGENT_OTEL_FEATURE_PROXY` | `true` | LLM API proxy ingestor |
| `AGENT_OTEL_FEATURE_HOOKS` | `true` | harness hook ingestor |
| `AGENT_OTEL_FEATURE_CONTENT_CAPTURE` | `false` | export prompts / tool I/O as logs |
| `AGENT_OTEL_FEATURE_PARTIAL_SPANS` | `true` | flush long-running spans periodically |
| `AGENT_OTEL_PARTIAL_SPAN_INTERVAL` | `5m` | partial span flush interval |
| `AGENT_OTEL_SHUTDOWN_TIMEOUT` | `10s` | graceful shutdown budget |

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
