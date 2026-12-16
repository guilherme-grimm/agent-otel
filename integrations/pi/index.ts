import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto";
import { detectResources, envDetector, resourceFromAttributes } from "@opentelemetry/resources";
import { TracerProvider, BatchSpanProcessor } from "@opentelemetry/sdk-trace";

import { type AssistantMessage, PiTracer } from "./tracer.ts";

export const FLAG = "AGENT_OTEL_PI";

export default function (pi: ExtensionAPI) {
  if (process.env[FLAG] !== "1") return;

  let provider: TracerProvider | undefined;
  let tracer: PiTracer | undefined;
  let sessionId: string | undefined;

  pi.on("session_start", (_event, ctx) => {
    sessionId = ctx.sessionManager.getSessionId();
    provider ??= new TracerProvider({
      resource: resourceFromAttributes({ "service.name": "pi" }).merge(
        detectResources({ detectors: [envDetector] }),
      ),
      spanProcessors: [new BatchSpanProcessor({ exporter: new OTLPTraceExporter() })],
    });
    tracer ??= new PiTracer(provider.getTracer("agent-otel-pi"), () => sessionId);
  });

  pi.on("agent_start", () => tracer?.agentStart());
  pi.on("before_provider_request", (_event, ctx) =>
    tracer?.requestStart({ provider: ctx.model?.provider, id: ctx.model?.id }),
  );
  pi.on("after_provider_response", (event) => tracer?.responseStatus(event.status));
  pi.on("message_update", (event) => {
    if (event.message.role === "assistant") tracer?.assistantChunk();
  });
  pi.on("message_end", (event) => {
    if (event.message.role === "assistant") tracer?.assistantEnd(event.message as AssistantMessage);
  });
  pi.on("tool_execution_start", (event) => tracer?.toolStart(event));
  pi.on("tool_execution_end", (event) => tracer?.toolEnd(event));
  pi.on("agent_settled", (event) => tracer?.agentSettled(event.aborted));

  pi.on("session_shutdown", async () => {
    tracer?.agentSettled(true);
    tracer = undefined;
    const p = provider;
    provider = undefined;
    await p?.shutdown();
  });
}
