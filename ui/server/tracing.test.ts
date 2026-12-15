import { afterAll, beforeAll, describe, expect, test } from "bun:test";

import { propagation, trace } from "@opentelemetry/api";
import { W3CTraceContextPropagator } from "@opentelemetry/core";
import { InMemorySpanExporter, SimpleSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace";

import { createApp } from "./app";
import { sessionCookie } from "./session";
import { fakeApi, quiet, testConfig } from "./testing/env";
import { samplerFromEnv, tracingConfigured } from "./tracing";

const config = testConfig();
const sessionId = `lore_sess_${"s".repeat(43)}`;
const incoming = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01";

describe("tracing configuration", () => {
  test("only an endpoint turns it on", () => {
    expect(tracingConfigured({})).toBe(false);
    expect(tracingConfigured({ OTEL_EXPORTER_OTLP_ENDPOINT: "http://collector:4318" })).toBe(true);
    expect(tracingConfigured({ OTEL_EXPORTER_OTLP_TRACES_ENDPOINT: "http://collector:4318/v1/traces" })).toBe(true);
    expect(tracingConfigured({ OTEL_EXPORTER_OTLP_ENDPOINT: "http://c:4318", OTEL_TRACES_EXPORTER: "none" })).toBe(false);
  });

  test("the sampler follows OTEL_TRACES_SAMPLER", () => {
    expect(samplerFromEnv({}).toString()).toContain("ParentBased");
    expect(samplerFromEnv({ OTEL_TRACES_SAMPLER: "always_off" }).toString()).toContain("AlwaysOff");
    expect(samplerFromEnv({ OTEL_TRACES_SAMPLER: "traceidratio", OTEL_TRACES_SAMPLER_ARG: "0.1" }).toString()).toContain("0.1");
  });
});

describe("spans through the /api proxy", () => {
  const exporter = new InMemorySpanExporter();
  const provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter })] });
  beforeAll(() => {
    trace.disable();
    trace.setGlobalTracerProvider(provider);
    propagation.setGlobalPropagator(new W3CTraceContextPropagator());
  });
  afterAll(() => {
    trace.disable();
    propagation.disable();
  });

  test("continue the browser's trace, hand the API the BFF's span, and hold no path", async () => {
    const api = fakeApi(() => Response.json({}));
    const app = createApp({ config, staticDir: "/nonexistent", log: quiet, fetch: api.fetch });
    const sealed = sessionCookie(config.sessionKeys).seal({ uid: 7, sid: sessionId }, Math.floor(Date.now() / 1000) + 600);
    await app.request("/api/v1/search?q=secret-words", {
      headers: { cookie: `__Host-lore_session=${sealed}`, traceparent: incoming },
    });

    await provider.forceFlush();
    const spans = exporter.getFinishedSpans();
    const server = spans.find((s) => s.name === "GET /api/*");
    const client = spans.find((s) => s.name === "api GET /api/*");
    expect(server?.spanContext().traceId).toBe("0af7651916cd43dd8448eb211c80319c");
    expect(client?.parentSpanContext?.spanId).toBe(server?.spanContext().spanId);

    const sent = api.calls[0]?.headers.get("traceparent") ?? "";
    expect(sent).toContain("0af7651916cd43dd8448eb211c80319c");
    expect(sent).toContain(client?.spanContext().spanId ?? "missing");
    for (const s of spans) {
      expect(JSON.stringify(s.attributes)).not.toContain("secret");
      expect(s.name).not.toContain("secret");
    }
  });
});
