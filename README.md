# agent-otel

[![ci](https://github.com/guilherme-grimm/agent-otel/actions/workflows/ci.yml/badge.svg)](https://github.com/guilherme-grimm/agent-otel/actions/workflows/ci.yml)

Self-hosted observability for coding agents. agent-otel brings traces from [Claude Code](https://code.claude.com/docs/en/monitoring-usage),
[opencode](https://github.com/anomalyco/opencode), [Pi](https://github.com/earendil-works/pi) and
[T3 Code](https://github.com/pingdotgg/t3code) into one shape and shows them in one Grafana dashboard:

- **Health**: turns, turn duration (p50, p95), and error rates for tool and model calls
- **Sessions**: how busy each session was and what failed in it
- **Tools and models**: exact percentiles, time to first token, cache hit rate
- **Failures and slow turns**: the calls behind them, linked to their traces

> **Status:** early. Names, configuration and dashboards may change without notice. The first implementation, a Go proxy,
> is tagged `archive/v0`; `main.go` is an empty placeholder for now.

## How it works

```
Claude Code ─┐
opencode ────┼─ OTLP ─▶ OpenTelemetry Collector ─▶ Tempo, Prometheus, VictoriaLogs ─▶ Grafana
Pi ──────────┘          (normalizes and filters)
```

Claude Code and opencode export OpenTelemetry themselves; Pi does it through the extension in this repository. The
collector gives their spans the same names and attributes, and the dashboard queries only those.

## Quick start

You need Docker with Compose, and at least one of the agents. To have an agent do the setup, use the
[install prompt](#install-with-your-agent).

```sh
git clone https://github.com/guilherme-grimm/agent-otel.git
cd agent-otel
make up
```

This starts [grafana/otel-lgtm](https://github.com/grafana/docker-otel-lgtm) with this repository's collector
configuration and dashboards, and [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/), which keeps logs for
14 days. Then:

1. [Connect an agent](#connect-your-agents).
2. Give it a task that uses a tool or two.
3. Open <http://localhost:3000> and pick the **Agent overview** dashboard.

`make down` stops the stack and keeps its data. To delete the data too, run
`docker compose -f deploy/compose.yaml down -v`.

> [!WARNING]
> The stack is for local use. Grafana gives every visitor admin rights without a login, OTLP accepts data from anyone,
> and ports 3000, 4317 and 4318 are published on all network interfaces. On a machine others can reach, prefix the ports
> in `deploy/compose.yaml` with `127.0.0.1:`, for example `"127.0.0.1:3000:3000"`.

## Install with your agent

Paste this into Claude Code, opencode, Pi or any other coding agent that can run commands:

```text
Install agent-otel on this machine: https://github.com/guilherme-grimm/agent-otel

1. Read the repository's README.md first. It is the source of truth for every command and setting below.
2. Check that Docker with Compose works and that ports 3000, 4317 and 4318 are free. If not, stop and tell me.
3. Clone the repository to ~/agent-otel, or use the existing clone. It has to stay there: the stack reads its files.
4. In deploy/compose.yaml, prefix the three published ports with 127.0.0.1: unless I ask for network access.
   Grafana has no login.
5. Run `make up`. Wait until http://localhost:3000/api/health answers, and until a POST of {} with content type
   application/json to http://localhost:4318/v1/traces returns 200.
6. Find which of Claude Code, opencode, Pi and T3 Code are installed. Ask me which ones to connect, then follow the
   README section for each. Merge into existing settings files: keep everything already there, and show me the change
   before you write it. If telemetry already goes to another endpoint, ask before you replace it.
7. Do not restart an agent or server that is in use, including the one you run in. Give me the command instead.
8. Leave the optional extras out, but tell me what they do.

Finish with what you changed, what I still have to do myself (such as restarting sessions or running
`/agent-otel on` in Pi), and the dashboard's address: http://localhost:3000, "Agent overview".
```

## Connect your agents

The examples assume the collector runs on the same machine. If it doesn't, replace `http://localhost:4318`.

### Claude Code

Add this to `~/.claude/settings.json`. New sessions pick it up.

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

### opencode

Needs opencode v2, which exports traces itself. Point its background server at the collector:

```sh
opencode service set env OTEL_EXPORTER_OTLP_ENDPOINT http://localhost:4318
opencode service restart
```

Commands the agent runs inherit the variable, so an instrumented test suite will export here too.

### Pi

Install the extension's dependencies and load it, from the root of this repository:

```sh
npm ci --prefix integrations/pi
pi -e ./integrations/pi
```

To load it every time, add the directory's absolute path to `extensions` in `~/.pi/agent/settings.json`.

Export is off until you turn it on inside Pi with `/agent-otel on`. The choice is saved; `/agent-otel off` and
`/agent-otel status` do what they say. `AGENT_OTEL_PI=1` or `0` overrides the saved choice.

The standard `OTEL_*` exporter and resource variables apply, with `http://localhost:4318` as the default endpoint. The
extension is built not to get in Pi's way: export errors are dropped silently, and shutdown waits at most 2 seconds for
the last export.

### T3 Code

Claude threads use the Claude Code settings above. OpenCode threads start their own server, so `opencode service set env`
does not reach them: set `OTEL_EXPORTER_OTLP_ENDPOINT` in the OpenCode provider's environment variables in T3 Code's
settings.

### Another agent

Any OTLP exporter can feed the dashboard if its spans have these attributes, which follow OpenTelemetry's
[GenAI conventions](https://opentelemetry.io/docs/specs/semconv/gen-ai/) except for `session.id` and `ttft_ms`:

| Span | `gen_ai.operation.name` | Other attributes |
| --- | --- | --- |
| One turn | `invoke_agent` | `session.id` |
| Model call | `chat` | `session.id`, `gen_ai.request.model`, `ttft_ms`, `gen_ai.usage.input_tokens`, `gen_ai.usage.cache_read.input_tokens` |
| Tool call | `execute_tool` | `session.id`, `gen_ai.tool.name` |

Model and tool calls are children of the turn. Failed spans have status `error` and, ideally, an `error.type`. The
resource's `service.name` is the name shown in the dashboard's harness filter.

## Optional extras

### Session titles

Without this, the dashboard shows bare session ids. `integrations/sessions/sessions.py` publishes the title and source
(`t3` or `cli`) of each session from the last 14 days:

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 python3 integrations/sessions/sessions.py
```

It pushes once per call, so run it from cron or a systemd timer, every few minutes at most. To give opencode sessions
under a directory their own source name, add `name=/absolute/path` arguments.

The script needs Python 3.9 or later and no packages. It reads the local state of T3 Code, opencode and Claude Code
read-only. Those formats are internal to each tool, so an update may break one of them; the script then reports it and
skips that tool.

### Host metrics

The **Host** dashboard shows whether the machine is near its CPU, memory or disk limits, and which programs use them.
It stays empty with `make up`, because a collector in a container would mostly report on itself.

To fill it, run the [contrib build](https://github.com/open-telemetry/opentelemetry-collector-contrib) of the collector
directly on the machine, instead of the one in the container:

```sh
otelcol-contrib --feature-gates=service.profilesSupport \
  --config=file:deploy/otelcol.yaml --config=file:deploy/hostmetrics.yaml
```

`deploy/otelcol.yaml` expects the backends on the same machine: Prometheus with its OTLP receiver on port 9090, Tempo's
OTLP/HTTP on 4418, and VictoriaLogs on 9428 unless `VICTORIA_LOGS_URL` says otherwise. `make up` does not publish those
ports, so this suits a setup where you run the backends yourself.

Processes are summed per executable name, without arguments.

### More Grafana data sources

To save memory, `deploy/grafana/grafana.env` turns off the bundled data sources this stack does not use, such as MySQL
and CloudWatch. To use one, remove it from the list and run `make up` again.

## Privacy

Everything goes to the endpoint you configure. This repository's configuration sends agent data nowhere else.

- **Prompts:** Claude Code redacts them by default. The Pi extension does not export prompts, replies or tool arguments.
- **Identity:** the collector removes the account email and ids that Claude Code attaches.
- **opencode:** its own traces include shell commands. The collector drops those spans, so an opencode that exports
  straight to another backend would leak them.
- **Error messages:** failed spans may carry the provider's or tool's error text.
- **Session titles:** if you publish them, they become Prometheus labels that anyone who can open Grafana can read.

## Troubleshooting

- **The dashboard is empty.** Widen the time range, then check that you started a new agent session after changing its
  settings. For Pi, run `/agent-otel status`.
- **The collector does not start.** Ports 3000, 4317 or 4318 may be taken. The stack's logs are in
  `docker compose -f deploy/compose.yaml logs`.
- **Your own TraceQL query misses spans of a long turn.** Tempo splits a long trace over several blocks, and a plain
  search returns the matches of only one. Add `| by(span:id)`, as the dashboard's tables do, to get every span.

## Repository layout

| Path | Contents |
| --- | --- |
| `deploy/` | Compose file, collector and Tempo configuration, Grafana dashboards |
| `integrations/pi/` | Pi extension (TypeScript) |
| `integrations/sessions/` | Session title exporter (Python) |
| `main.go` | Placeholder for the Go binary |

## Contributing

Issues and pull requests are welcome. For a larger change, open an issue first so we can agree on the approach.

`make ci` runs every check. It needs the Go version in `go.mod`, [golangci-lint](https://golangci-lint.run) v2, Node.js
22.19 or later, and Python 3. If you only touched one integration, `make pi` or `make sessions` is enough. `make help`
lists all targets.

When reporting a problem, include the agent and its version. Check traces and screenshots for private data before
posting them.

## License

[Apache License 2.0](LICENSE)
