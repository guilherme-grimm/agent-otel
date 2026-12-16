import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

import type { Exporter } from "./export.ts";
import { isEnabled, setEnabled, statePath } from "./state.ts";
import type { AssistantMessage, PiTracer } from "./tracer.ts";

const COMMAND = "agent-otel";

export default function (pi: ExtensionAPI) {
  let enabled = isEnabled();
  let exporter: Exporter | undefined;
  let sessionId: string | undefined;

  const trace = (fn: (t: PiTracer) => void) => {
    if (!exporter) return;
    try {
      fn(exporter.tracer);
    } catch {}
  };

  const start = async () => {
    if (!enabled || exporter) return;
    try {
      const { open } = await import("./export.ts");
      exporter = open(() => sessionId);
    } catch {
      exporter = undefined;
    }
  };

  const stop = async () => {
    const e = exporter;
    exporter = undefined;
    if (!e) return;
    try {
      e.tracer.agentSettled(true);
      await e.shutdown();
    } catch {}
  };

  const notify = (ctx: ExtensionContext, text: string) => {
    if (ctx.hasUI) ctx.ui.notify(text, "info");
  };

  pi.registerCommand(COMMAND, {
    description: "Turn agent-otel trace export on or off: /agent-otel on|off|status",
    handler: async (args, ctx) => {
      const arg = args.trim();
      if (arg === "on" || arg === "off") {
        enabled = arg === "on";
        const saved = setEnabled(enabled);
        await (enabled ? start() : stop());
        notify(ctx, `agent-otel ${arg}${saved ? "" : ` (could not save ${statePath()})`}`);
        return;
      }
      notify(ctx, `agent-otel is ${enabled ? "on" : "off"}${enabled && !exporter ? " but could not start" : ""}`);
    },
  });

  pi.on("session_start", async (_event, ctx) => {
    sessionId = ctx.sessionManager.getSessionId();
    await start();
  });
  pi.on("agent_start", () => trace((t) => t.agentStart()));
  pi.on("before_provider_request", (_event, ctx) =>
    trace((t) => t.requestStart({ provider: ctx.model?.provider, id: ctx.model?.id })),
  );
  pi.on("after_provider_response", (event) => trace((t) => t.responseStatus(event.status)));
  pi.on("message_update", (event) => {
    if (event.message.role === "assistant") trace((t) => t.assistantChunk());
  });
  pi.on("message_end", (event) => {
    if (event.message.role === "assistant") trace((t) => t.assistantEnd(event.message as AssistantMessage));
  });
  pi.on("tool_execution_start", (event) => trace((t) => t.toolStart(event)));
  pi.on("tool_execution_end", (event) => trace((t) => t.toolEnd(event)));
  pi.on("agent_settled", (event) => trace((t) => t.agentSettled(event.aborted)));
  pi.on("session_shutdown", stop);
}
