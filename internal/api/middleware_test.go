package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
)

func TestRequestLine(t *testing.T) {
	var buf bytes.Buffer
	h := NewServer(&Options{
		Auth:   new(signedIn),
		Inbox:  new(fakeInbox),
		Logger: slog.New(slog.NewJSONHandler(&buf, nil)),
	}).Handler()
	rec := do(t, h, http.MethodGet, BasePath+"/inbox?owner=secret-org", goodSession, "")

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("request line %q: %v", buf.String(), err)
	}
	if line["msg"] != "request" || line["user_id"] != float64(7) || line["status"] != float64(http.StatusOK) {
		t.Errorf("request line = %v, want user 7 and status 200", line)
	}
	if line["route"] != "GET /api/v1/inbox" {
		t.Errorf("route = %v, want the pattern", line["route"])
	}
	if line["bytes"] != float64(rec.Body.Len()) {
		t.Errorf("bytes = %v, want %d", line["bytes"], rec.Body.Len())
	}
	if bytes.Contains(buf.Bytes(), []byte("secret-org")) {
		t.Errorf("request line holds the query string: %s", buf.String())
	}
}
