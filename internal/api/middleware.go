package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/donaldgifford/lore/internal/observability"
)

// requestIDHeader carries the request id in both directions.
const requestIDHeader = "X-Request-Id"

// requestIDRE is what an incoming request id may be. Anything else is
// replaced, so a client cannot put arbitrary text in the logs.
var requestIDRE = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

type requestIDKey struct{}

// requestIDFrom returns the request id set by withRequestID, or "".
func requestIDFrom(ctx context.Context) string {
	id, ok := ctx.Value(requestIDKey{}).(string)
	if !ok {
		return ""
	}
	return id
}

// withRequestID keeps a well-formed incoming X-Request-Id or makes one,
// puts it in the context and echoes it on the response.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if !requestIDRE.MatchString(id) {
			id = newRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func newRequestID() string {
	var b [12]byte
	// crypto/rand.Read never fails.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// statusWriter records the status a handler wrote, and how many bytes.
type statusWriter struct {
	http.ResponseWriter

	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// requestLine collects what the access log reports that is only known
// below it: who the request turned out to be.
type requestLine struct {
	userID int64
}

type requestLineKey struct{}

// noteUser records the signed-in person's GitHub id for the request's
// log line (IMPL-0002 question 14): a number, not a login.
func noteUser(ctx context.Context, id int64) {
	if l, ok := ctx.Value(requestLineKey{}).(*requestLine); ok {
		l.userID = id
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withAccessLog logs one line per request: method, the route pattern (not
// the path, which can carry names), status, response size, duration, and
// the signed-in person's GitHub id when there is one.
func withAccessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		line := new(requestLine)
		ctx := context.WithValue(r.Context(), requestLineKey{}, line)
		// The mux sets Pattern on the request it is given, so read it
		// from that one.
		r = r.WithContext(ctx)
		next.ServeHTTP(sw, r)
		observability.NameServerSpan(r, r.Pattern)
		attrs := []any{
			observability.FieldMethod, r.Method,
			observability.FieldRoute, observability.LogSafe(r.Pattern),
			observability.FieldStatus, sw.status,
			observability.FieldBytes, sw.bytes,
			observability.FieldDurationMS, time.Since(start).Milliseconds(),
			observability.FieldRequestID, requestIDFrom(ctx),
		}
		if line.userID != 0 {
			attrs = append(attrs, observability.FieldUserID, line.userID)
		}
		log.InfoContext(ctx, "request", attrs...)
	})
}

// withRecover turns a handler panic into a 500 problem instead of a
// dropped connection, and logs it.
func withRecover(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		defer func() {
			if v := recover(); v != nil {
				log.ErrorContext(ctx, "handler panic", "panic", v, observability.FieldRequestID, requestIDFrom(ctx))
				WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
