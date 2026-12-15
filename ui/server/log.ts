// Logger writes one JSON line per event, in the shape the Go service's slog uses.
export type Logger = (level: "info" | "warn" | "error", msg: string, attrs?: Record<string, unknown>) => void;

// Field names shared with the Go roles (internal/observability/fields.go),
// for log lines and span attributes alike. No login, repository name or
// query text is ever one of them.
export const Field = {
  requestId: "request_id",
  userId: "user_id",
  method: "method",
  route: "route",
  status: "status",
  bytes: "bytes",
  durationMs: "duration_ms",
  traceId: "trace_id",
  spanId: "span_id",
  error: "error",
} as const;

export const jsonLogger: Logger = (level, msg, attrs = {}) => {
  const line = JSON.stringify({ time: new Date().toISOString(), level, msg, ...attrs });
  (level === "info" ? console.log : console.error)(line);
};

export const discardLogger: Logger = () => {};
