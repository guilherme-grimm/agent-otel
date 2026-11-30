# ADR 0001: Sidecar architecture

- Status: accepted
- Date: 2026-11-30

## Context

AI agent harnesses (Claude Code, Codex, Pi, …) should be observable like any
other system: traces, metrics and logs in the OpenTelemetry standard, landing
in an LGTM stack. Native harness telemetry, where it exists, emits metrics and
events but no span tree of turn → tool → subagent.

## Decisions

1. **Ingestion = LLM API proxy + harness hooks.** The proxy (via
   `*_BASE_URL`) sees every model call and works with any harness. Hooks give
   exact tool timings. Setup scripts, runnable by agents themselves, configure
   both in one step.
2. **Correlation keys: `session_id` → `prompt_id` → `agent_id` →
   `tool_use_id`.** Verified for Claude Code in
   [spike 0001](../spikes/0001-claude-code-correlation.md): session and agent
   IDs arrive as request headers, and `tool_use_id` matches 1:1 across proxy and
   hooks. Codex and Pi still pending.
3. **One trace per user turn** (`prompt_id` for Claude Code), `session.id` as
   attribute, span links between turns. The turn is the root `invoke_agent`
   span; model calls and tool calls are its children (siblings in time order,
   not tool-under-call: a tool can start before its call's stream is
   observed). Subagents are `invoke_agent` spans under the spawning tool span
   and may outlive it (background subagents). **Span IDs are deterministic**
   (hashes of session, turn, agent and tool_use ids), so each span is
   exported as soon as it ends, in any order, and Tempo assembles the tree.
   Ordering assumption: turn and subagent start hooks are synchronous, so
   they reach the sidecar before the model calls they cause. Model calls may
   arrive late (they are observed at stream end), and land in their turn by
   start time. Head sampling is disabled (it would split these trees); sample
   in the collector.
4. **Long turns:** child spans export as they finish. With `PartialSpans`
   enabled, every `PARTIAL_SPAN_INTERVAL` each open turn and subagent gets a
   **progress span**: a child of the run spanning start→now, with its own
   deterministic ID and `agent.span.partial=true`. (Re-exporting the run's
   own span ID was the original plan, but Tempo keeps duplicate span IDs
   side by side rather than superseding — verified — so it would show
   duplicate roots.) On shutdown, open runs and tools close as `interrupted`
   / `unknown`; idle sessions are evicted on a ticker, without traffic.
5. **Fail-open.** The proxy forwards raw traffic on any internal error; the
   hook client uses short timeouts and drops events rather than block.
   Streaming (SSE) is passed through unbuffered; telemetry is off the hot path.
6. **Semantic conventions:** OTel GenAI semconv pinned to v1.41.0 (in
   otel-go v1.47 the v1.42+ packages ship without `gen_ai.*`), custom
   `agent.*` only where semconv has no equivalent. Each harness is exported
   as its own `service.name`. No unbounded IDs on metric
   labels; use exemplars.
7. **Static feature flags.** Env vars read once at startup; change = redeploy.
8. **Providers in v0:** Anthropic Messages, OpenAI Responses + Chat Completions.
9. **Harness order:** Claude Code, then Pi and Codex. Codex with ChatGPT login
   may not honor a custom base URL → hooks/native OTLP only there.
10. **Out of v0:** cost tracking, hardened redaction (internal tool; basic
    auth-header stripping and size caps only).

## Code layout

Hexagonal, enforced by `depguard` in `.golangci.yml`:

- `internal/dto/` — contracts (entities, interfaces, errors). The spine.
- `internal/domain/` — correlation, span building. Stdlib + dto only.
- `internal/adapter/` — OTel exporters, upstream LLM clients.
- `internal/handler/` — HTTP: proxy, hook receiver, health.
- `cmd/sidecar/` — composition root only.
