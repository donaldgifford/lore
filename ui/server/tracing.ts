import {
  type Context,
  context as otelContext,
  propagation,
  type Span,
  SpanKind,
  SpanStatusCode,
  type Tracer,
  trace,
} from "@opentelemetry/api";
import {
  CompositePropagator,
  ExportResultCode,
  W3CBaggagePropagator,
  W3CTraceContextPropagator,
} from "@opentelemetry/core";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http";
import { resourceFromAttributes } from "@opentelemetry/resources";
import {
  AlwaysOffSampler,
  AlwaysOnSampler,
  BatchSpanProcessor,
  ParentBasedSampler,
  type Sampler,
  type SpanExporter,
  TraceIdRatioBasedSampler,
  TracerProvider,
} from "@opentelemetry/sdk-trace";
import type { MiddlewareHandler } from "hono";

import { Field, type Logger } from "./log";

// The BFF's spans (IMPL-0002 question 13): a server span for each request
// that continues the browser's traceparent or starts a trace, and a client
// span for each call to the API that sends its own traceparent on. Like
// the Go roles, it is configured only by the standard OTEL_* variables,
// and with no endpoint nothing is exported. Spans carry the route
// pattern, never the path or query: a path can name a repository.

export const tracerName = "lore-ui";

const attr = {
  method: "http.request.method",
  route: "http.route",
  status: "http.response.status_code",
} as const;

export type Env = Record<string, string | undefined>;

// tracingConfigured mirrors internal/observability: an endpoint is set,
// and OTEL_TRACES_EXPORTER is not "none".
export function tracingConfigured(env: Env): boolean {
  if ((env.OTEL_TRACES_EXPORTER ?? "").trim().toLowerCase() === "none") {
    return false;
  }
  return Boolean(env.OTEL_EXPORTER_OTLP_ENDPOINT || env.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT);
}

// samplerFromEnv reads OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG as
// the Go SDK does. The default is parent-based always-on.
export function samplerFromEnv(env: Env): Sampler {
  const ratio = Number.parseFloat(env.OTEL_TRACES_SAMPLER_ARG ?? "");
  const arg = Number.isFinite(ratio) ? Math.min(Math.max(ratio, 0), 1) : 1;
  switch ((env.OTEL_TRACES_SAMPLER ?? "").trim().toLowerCase()) {
    case "always_on":
      return new AlwaysOnSampler();
    case "always_off":
      return new AlwaysOffSampler();
    case "traceidratio":
      return new TraceIdRatioBasedSampler(arg);
    case "parentbased_always_off":
      return new ParentBasedSampler({ root: new AlwaysOffSampler() });
    case "parentbased_traceidratio":
      return new ParentBasedSampler({ root: new TraceIdRatioBasedSampler(arg) });
    default:
      return new ParentBasedSampler({ root: new AlwaysOnSampler() });
  }
}

// watched logs the first failed export and counts the rest, so a wrong
// endpoint does not look like success.
function watched(exporter: SpanExporter, log: Logger): SpanExporter & { failures: () => number } {
  let failures = 0;
  return {
    export(spans, done) {
      exporter.export(spans, (result) => {
        if (result.code !== ExportResultCode.SUCCESS) {
          failures++;
          if (failures === 1) {
            log("warn", "trace export failed; later failures are not logged", {
              spans: spans.length,
              [Field.error]: String(result.error ?? "unknown"),
            });
          }
        }
        done(result);
      });
    },
    shutdown: () => exporter.shutdown(),
    forceFlush: () => exporter.forceFlush?.() ?? Promise.resolve(),
    failures: () => failures,
  };
}

// initTracing installs the W3C propagator always, so a traceparent passes
// through even when nothing is exported, and a tracer provider exporting
// over OTLP/HTTP when an endpoint is set.
export function initTracing(env: Env, log: Logger, version = "dev"): { enabled: boolean; shutdown: () => Promise<void> } {
  propagation.setGlobalPropagator(
    new CompositePropagator({ propagators: [new W3CTraceContextPropagator(), new W3CBaggagePropagator()] }),
  );
  if (!tracingConfigured(env)) {
    return { enabled: false, shutdown: () => Promise.resolve() };
  }
  const provider = new TracerProvider({
    resource: resourceFromAttributes({ "service.name": env.OTEL_SERVICE_NAME || "lore-ui", "service.version": version }),
    sampler: samplerFromEnv(env),
    spanProcessors: [new BatchSpanProcessor({ exporter: watched(new OTLPTraceExporter(), log) })],
  });
  trace.setGlobalTracerProvider(provider);
  return { enabled: true, shutdown: () => provider.shutdown() };
}

function tracer(): Tracer {
  return trace.getTracer(tracerName);
}

// contexts holds each request's server span, for the calls it makes to
// the API. Keyed by the request, so nothing else has to carry it.
const contexts = new WeakMap<Request, Context>();

// traceContextOf is the context of req's server span, if it has one.
export function traceContextOf(req: Request): Context | undefined {
  return contexts.get(req);
}

// serverSpans continues the browser's traceparent or starts a trace, and
// names the span after the matched route pattern ("GET /api/*").
export function serverSpans(): MiddlewareHandler {
  return async (c, next) => {
    const parent = propagation.extract(otelContext.active(), Object.fromEntries(c.req.raw.headers));
    const span = tracer().startSpan(
      `HTTP ${c.req.method}`,
      { kind: SpanKind.SERVER, attributes: { [attr.method]: c.req.method } },
      parent,
    );
    contexts.set(c.req.raw, trace.setSpan(parent, span));
    try {
      await next();
    } finally {
      const route = c.req.routePath;
      span.updateName(`${c.req.method} ${route}`);
      span.setAttribute(attr.route, route);
      span.setAttribute(attr.status, c.res.status);
      if (c.res.status >= 500) {
        span.setStatus({ code: SpanStatusCode.ERROR });
      }
      span.end();
    }
  };
}

// clientSpan starts the span of a call to the API under parent, and sets
// its traceparent on headers, replacing any the browser sent.
export function clientSpan(parent: Context | undefined, method: string, route: string, headers: Headers): Span {
  const ctx = parent ?? otelContext.active();
  const span = tracer().startSpan(
    `api ${method} ${route}`,
    { kind: SpanKind.CLIENT, attributes: { [attr.method]: method, [attr.route]: route } },
    ctx,
  );
  headers.delete("traceparent");
  headers.delete("tracestate");
  const carrier: Record<string, string> = {};
  propagation.inject(trace.setSpan(ctx, span), carrier);
  for (const [k, v] of Object.entries(carrier)) {
    headers.set(k, v);
  }
  return span;
}

// endClientSpan records the API's answer, or that there was none.
export function endClientSpan(span: Span, status: number | undefined): void {
  if (status === undefined) {
    span.setStatus({ code: SpanStatusCode.ERROR, message: "unreachable" });
  } else {
    span.setAttribute(attr.status, status);
    if (status >= 500) {
      span.setStatus({ code: SpanStatusCode.ERROR });
    }
  }
  span.end();
}
