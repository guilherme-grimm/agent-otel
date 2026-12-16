import assert from "node:assert/strict";
import { test } from "node:test";

import { SpanStatusCode } from "@opentelemetry/api";
import {
  TracerProvider,
  InMemorySpanExporter,
  type ReadableSpan,
  SimpleSpanProcessor,
} from "@opentelemetry/sdk-trace";

import { PiTracer } from "./tracer.ts";

function setup(session = "s1") {
  const exporter = new InMemorySpanExporter();
  const provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter })] });
  let t = 1_000;
  const tracer = new PiTracer(provider.getTracer("test"), () => session, () => (t += 10));
  const spans = () => exporter.getFinishedSpans();
  return { tracer, spans };
}

function byName(spans: ReadableSpan[], name: string): ReadableSpan {
  const s = spans.find((x) => x.name === name);
  assert.ok(s, `missing span ${name}; have ${spans.map((x) => x.name).join(", ")}`);
  return s;
}

function parentOf(s: ReadableSpan): string | undefined {
  return s.parentSpanContext?.spanId;
}

test("a run becomes one trace: invoke_agent with chat and tool children", () => {
  const { tracer, spans } = setup();
  tracer.agentStart();
  tracer.requestStart({ provider: "opencode-go", id: "glm-5.3-flash" });
  tracer.responseStatus(200);
  tracer.assistantChunk();
  tracer.assistantChunk();
  tracer.assistantEnd({
    role: "assistant",
    model: "glm-5.3-flash",
    responseId: "chatcmpl-1",
    stopReason: "toolUse",
    usage: { input: 311, output: 41, cacheRead: 6720, cacheWrite: 0 },
  });
  tracer.toolStart({ toolCallId: "t1", toolName: "bash" });
  tracer.toolStart({ toolCallId: "t2", toolName: "bash" });
  tracer.toolEnd({ toolCallId: "t2", isError: true });
  tracer.toolEnd({ toolCallId: "t1", isError: false });
  tracer.agentSettled(false);

  const all = spans();
  assert.deepEqual(all.map((s) => s.name).sort(), [
    "chat glm-5.3-flash",
    "execute_tool bash",
    "execute_tool bash",
    "invoke_agent pi",
  ]);
  const run = byName(all, "invoke_agent pi");
  assert.equal(parentOf(run), undefined);
  assert.equal(run.attributes["gen_ai.conversation.id"], "s1");
  for (const s of all.filter((x) => x !== run)) {
    assert.equal(s.spanContext().traceId, run.spanContext().traceId);
    assert.equal(parentOf(s), run.spanContext().spanId);
  }

  const chat = byName(all, "chat glm-5.3-flash");
  assert.equal(chat.attributes["gen_ai.usage.input_tokens"], 311 + 6720);
  assert.equal(chat.attributes["gen_ai.usage.cache_read.input_tokens"], 6720);
  assert.equal(chat.attributes["gen_ai.usage.output_tokens"], 41);
  assert.equal(chat.attributes["gen_ai.response.id"], "chatcmpl-1");
  assert.equal(chat.attributes["ttft_ms"], 10);
  assert.equal(chat.status.code, SpanStatusCode.UNSET);

  const failed = all.find((s) => s.attributes["gen_ai.tool.call.id"] === "t2");
  assert.equal(failed?.status.code, SpanStatusCode.ERROR);
  assert.equal(failed?.attributes["error.type"], "tool_error");
});

test("a tool called by another tool nests under it", () => {
  const { tracer, spans } = setup();
  tracer.agentStart();
  tracer.toolStart({ toolCallId: "outer", toolName: "codemode" });
  tracer.toolStart({ toolCallId: "inner", toolName: "read", parentToolCallId: "outer" });
  tracer.toolEnd({ toolCallId: "inner", isError: false });
  tracer.toolEnd({ toolCallId: "outer", isError: false });
  tracer.agentSettled(false);

  const all = spans();
  const outer = byName(all, "execute_tool codemode");
  assert.equal(parentOf(byName(all, "execute_tool read")), outer.spanContext().spanId);
});

test("an aborted run closes whatever is still open as errors", () => {
  const { tracer, spans } = setup();
  tracer.agentStart();
  tracer.requestStart({ id: "m" });
  tracer.toolStart({ toolCallId: "t1", toolName: "bash" });
  tracer.agentSettled(true);

  const all = spans();
  assert.equal(all.length, 3);
  for (const s of all) {
    assert.equal(s.status.code, SpanStatusCode.ERROR);
    assert.equal(s.attributes["error.type"], "aborted");
  }
});

test("a provider error marks the chat span", () => {
  const { tracer, spans } = setup();
  tracer.agentStart();
  tracer.requestStart({ id: "m" });
  tracer.responseStatus(429);
  tracer.assistantEnd({ role: "assistant", stopReason: "error", errorMessage: "rate limited" });
  tracer.agentSettled(false);

  const chat = byName(spans(), "chat m");
  assert.equal(chat.status.code, SpanStatusCode.ERROR);
  assert.equal(chat.attributes["http.response.status_code"], 429);
  assert.equal(chat.attributes["error.type"], "error");
});

test("retries within one run stay in the same trace", () => {
  const { tracer, spans } = setup("");
  tracer.agentStart();
  tracer.agentStart();
  tracer.requestStart({ id: "m" });
  tracer.requestStart({ id: "m" });
  tracer.assistantEnd({ role: "assistant", stopReason: "stop" });
  tracer.agentSettled(false);

  const all = spans();
  assert.equal(all.filter((s) => s.name === "invoke_agent pi").length, 1);
  const chats = all.filter((s) => s.name === "chat m");
  assert.equal(chats.length, 2);
  assert.equal(chats.filter((s) => s.attributes["error.type"] === "interrupted").length, 1);
  assert.equal(byName(all, "invoke_agent pi").attributes["gen_ai.conversation.id"], undefined);
});
