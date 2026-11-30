# Spike 0001: Claude Code proxy ↔ hook correlation

- Date: 2026-11-30
- Harness: Claude Code 2.1.332, `claude -p --model haiku`, OAuth (subscription) login
- Setup: logging reverse proxy via `ANTHROPIC_BASE_URL`, command hooks on
  SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, SubagentStart,
  SubagentStop, Stop, SessionEnd
- Scenario: root agent spawns a subagent (Glob + Read), then runs Bash (denied
  by permissions)

## Verdict

**Correlation works, and is easier than planned.** `tool_use_id` matches 1:1
across proxy responses, proxy requests and hooks, and Claude Code also sends
session and agent identity as HTTP headers.

## Findings

### Proxy side

- Base URL override works with **OAuth login**, not just API keys.
- Every `/v1/messages` request carries:
  - `X-Claude-Code-Session-Id` — equals hook `session_id`
  - `X-Claude-Code-Agent-Id` — present only on subagent requests; equals hook
    `agent_id`. Absent = root agent.
  - `User-Agent: claude-cli/<version> (...)`, `X-App: cli` — harness detection
- A startup `GET /api/hello` is sent; must be proxied, not traced as an LLM call.
- All model calls are `stream: true` (SSE). Events: `message_start` (input,
  cache-read, cache-write tokens), `content_block_start` (tool_use name + id),
  `message_delta` (output tokens, `stop_reason`), `message_stop`. TTFT is
  measurable at the first `content_block_delta`.
- Messages may include **`role: "system"` entries mid-conversation** and
  `tool_addition` blocks. Tool results are therefore not always in
  `messages[-1]`: scan all messages after the last assistant message.
- `metadata.user_id` is a JSON string containing `device_id`, `account_uuid`,
  `session_id`. **Never export it**; extract only `session_id`.

### Hook side

- Every hook has `session_id`. Tool and Stop hooks also carry **`prompt_id`**,
  a natural per-turn ID → trace boundary (one trace per `prompt_id`).
- Subagent tool hooks carry `agent_id` + `agent_type`; root tool hooks don't.
- `PostToolUse` includes `duration_ms` (tool execution time, as measured by the harness).
- The subagent tool is named **`Agent`** (not `Task`). Its PostToolUse
  `duration_ms` covers the whole subagent run.
- `SubagentStart`/`SubagentStop` exist and carry `agent_id`;
  `SubagentStop` has `agent_transcript_path`.

### The join

```
req1 root  → tool_use Agent:toolu_011f…   ═ PreToolUse(Agent, toolu_011f…)
  SubagentStart a542…
  req2 agent=a542 → tool_use Glob:toolu_015f…, Read:toolu_019n…  ═ Pre/Post hooks, agent_id=a542
  req3 agent=a542 ← tool_results toolu_015f…, toolu_019n… → end_turn
  SubagentStop a542…                      ═ PostToolUse(Agent, toolu_011f…)
req4 root  ← tool_result toolu_011f… → tool_use Bash:toolu_014a…  ═ PreToolUse(Bash)
req5 root  ← tool_result toolu_014a… (is_error: "requires approval") → end_turn
```

### Gaps

- **Denied tools get PreToolUse but no PostToolUse.** The proxy closes this:
  the next request carries the `tool_result` with `is_error: true`. Without the
  proxy, the span must be closed at `Stop` with status `unknown`.
- Proxy requests don't carry `prompt_id`; LLM spans are attached to the turn
  by session/agent + time window between `UserPromptSubmit` and `Stop`, or via
  the tool_use_id chain.

## Consequences for the design

1. Correlation keys: `session_id` (header/hook) → `prompt_id` (hook, trace) →
   `agent_id` (header/hook, subagent span) → `tool_use_id` (tool span).
2. Proxy ingestor must parse SSE incrementally, off the hot path.
3. Tool span start/end prefers hooks; falls back to proxy timestamps
   (tool_use emitted → tool_result sent) when a hook is missing.
4. Strip `metadata` and auth headers before anything is recorded.
5. Next: repeat for Codex and Pi.
