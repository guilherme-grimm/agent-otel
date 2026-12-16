import { context, type Span, SpanKind, SpanStatusCode, trace, type Tracer } from "@opentelemetry/api";

export interface Usage {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
}

export interface AssistantMessage {
  role: "assistant";
  provider?: string;
  model?: string;
  responseId?: string;
  stopReason?: string;
  errorMessage?: string;
  usage?: Usage;
}

export interface ToolStart {
  toolCallId: string;
  toolName: string;
  parentToolCallId?: string;
}

export interface ToolEnd {
  toolCallId: string;
  isError: boolean;
}

export interface RequestedModel {
  provider?: string;
  id?: string;
}

const AGENT_NAME = "pi";

export class PiTracer {
  private run: Span | undefined;
  private chat: Span | undefined;
  private chatStart = 0;
  private firstChunk = false;
  private readonly tools = new Map<string, Span>();
  private readonly tracer: Tracer;
  private readonly sessionId: () => string | undefined;
  private readonly now: () => number;

  constructor(tracer: Tracer, sessionId: () => string | undefined, now: () => number = Date.now) {
    this.tracer = tracer;
    this.sessionId = sessionId;
    this.now = now;
  }

  agentStart(): void {
    if (this.run) return;
    this.run = this.tracer.startSpan(`invoke_agent ${AGENT_NAME}`, {
      kind: SpanKind.INTERNAL,
      startTime: this.now(),
      attributes: {
        "gen_ai.operation.name": "invoke_agent",
        "gen_ai.agent.name": AGENT_NAME,
        ...this.sessionAttributes(),
      },
    });
  }

  requestStart(model: RequestedModel): void {
    this.endChat("interrupted");
    this.chatStart = this.now();
    this.firstChunk = false;
    this.chat = this.tracer.startSpan(
      `chat ${model.id ?? "unknown"}`,
      {
        kind: SpanKind.CLIENT,
        startTime: this.chatStart,
        attributes: {
          "gen_ai.operation.name": "chat",
          ...(model.provider ? { "gen_ai.provider.name": model.provider } : {}),
          ...(model.id ? { "gen_ai.request.model": model.id } : {}),
          ...this.sessionAttributes(),
        },
      },
      this.parentContext(),
    );
  }

  responseStatus(status: number): void {
    if (!this.chat) return;
    this.chat.setAttribute("http.response.status_code", status);
    if (status >= 400) {
      this.chat.setAttribute("error.type", String(status));
      this.chat.setStatus({ code: SpanStatusCode.ERROR });
    }
  }

  assistantChunk(): void {
    if (!this.chat || this.firstChunk) return;
    this.firstChunk = true;
    this.chat.setAttribute("ttft_ms", this.now() - this.chatStart);
  }

  assistantEnd(message: AssistantMessage): void {
    const span = this.chat;
    if (!span) return;
    if (message.model) {
      span.updateName(`chat ${message.model}`);
      span.setAttribute("gen_ai.response.model", message.model);
    }
    if (message.responseId) span.setAttribute("gen_ai.response.id", message.responseId);
    if (message.stopReason) span.setAttribute("gen_ai.response.finish_reasons", [message.stopReason]);
    if (message.usage) {
      const u = message.usage;
      span.setAttributes({
        "gen_ai.usage.input_tokens": u.input + u.cacheRead + u.cacheWrite,
        "gen_ai.usage.output_tokens": u.output,
        "gen_ai.usage.cache_read.input_tokens": u.cacheRead,
        "gen_ai.usage.cache_write.input_tokens": u.cacheWrite,
      });
    }
    if (message.stopReason === "error" || message.stopReason === "aborted") {
      span.setAttribute("error.type", message.stopReason);
      span.setStatus({ code: SpanStatusCode.ERROR, message: message.errorMessage });
    }
    span.end(this.now());
    this.chat = undefined;
  }

  toolStart(tool: ToolStart): void {
    const parent = tool.parentToolCallId ? this.tools.get(tool.parentToolCallId) : undefined;
    const span = this.tracer.startSpan(
      `execute_tool ${tool.toolName}`,
      {
        kind: SpanKind.INTERNAL,
        startTime: this.now(),
        attributes: {
          "gen_ai.operation.name": "execute_tool",
          "gen_ai.tool.name": tool.toolName,
          "gen_ai.tool.call.id": tool.toolCallId,
          ...this.sessionAttributes(),
        },
      },
      parent ? trace.setSpan(context.active(), parent) : this.parentContext(),
    );
    this.tools.set(tool.toolCallId, span);
  }

  toolEnd(tool: ToolEnd): void {
    const span = this.tools.get(tool.toolCallId);
    if (!span) return;
    if (tool.isError) {
      span.setAttribute("error.type", "tool_error");
      span.setStatus({ code: SpanStatusCode.ERROR });
    }
    span.end(this.now());
    this.tools.delete(tool.toolCallId);
  }

  agentSettled(aborted: boolean): void {
    this.endChat(aborted ? "aborted" : "interrupted");
    for (const [id, span] of this.tools) {
      span.setAttribute("error.type", aborted ? "aborted" : "interrupted");
      span.setStatus({ code: SpanStatusCode.ERROR });
      span.end(this.now());
      this.tools.delete(id);
    }
    if (!this.run) return;
    if (aborted) {
      this.run.setAttribute("error.type", "aborted");
      this.run.setStatus({ code: SpanStatusCode.ERROR });
    }
    this.run.end(this.now());
    this.run = undefined;
  }

  private endChat(reason: string): void {
    if (!this.chat) return;
    this.chat.setAttribute("error.type", reason);
    this.chat.setStatus({ code: SpanStatusCode.ERROR });
    this.chat.end(this.now());
    this.chat = undefined;
  }

  private parentContext() {
    return this.run ? trace.setSpan(context.active(), this.run) : context.active();
  }

  private sessionAttributes(): Record<string, string> {
    const id = this.sessionId();
    return id ? { "gen_ai.conversation.id": id, "session.id": id } : {};
  }
}
