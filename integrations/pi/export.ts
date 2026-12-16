import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto";
import { detectResources, envDetector, resourceFromAttributes } from "@opentelemetry/resources";
import { BatchSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace";

import { PiTracer } from "./tracer.ts";

const EXPORT_TIMEOUT_MS = 1000;
const SHUTDOWN_TIMEOUT_MS = 2000;

export interface Exporter {
  tracer: PiTracer;
  shutdown(): Promise<void>;
}

export function open(sessionId: () => string | undefined): Exporter {
  const provider = new TracerProvider({
    resource: resourceFromAttributes({ "service.name": "pi" }).merge(detectResources({ detectors: [envDetector] })),
    spanProcessors: [
      new BatchSpanProcessor({
        exporter: new OTLPTraceExporter({ timeoutMillis: EXPORT_TIMEOUT_MS }),
        exportTimeoutMillis: EXPORT_TIMEOUT_MS,
      }),
    ],
  });
  return {
    tracer: new PiTracer(provider.getTracer("agent-otel-pi"), sessionId),
    shutdown: () => withTimeout(provider.shutdown(), SHUTDOWN_TIMEOUT_MS),
  };
}

function withTimeout(p: Promise<void>, ms: number): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    timer.unref();
    p.then(resolve, resolve).finally(() => clearTimeout(timer));
  });
}
