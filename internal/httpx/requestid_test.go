package httpx_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/httpx"
)

func serve(t *testing.T, header string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var seen string
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = httpx.RequestIDFrom(r.Context())
	}), httpx.RequestID())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if header != "" {
		req.Header.Set(httpx.RequestIDHeader, header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, seen
}

func TestRequestIDIsGeneratedAndReturned(t *testing.T) {
	rec, seen := serve(t, "")
	got := rec.Header().Get(httpx.RequestIDHeader)
	if len(got) != 16 || got != seen {
		t.Errorf("header = %q, context = %q", got, seen)
	}
	if other, _ := serve(t, ""); other.Header().Get(httpx.RequestIDHeader) == got {
		t.Error("two requests got the same id")
	}
}

func TestRequestIDFromCallerIsKept(t *testing.T) {
	for _, id := range []string{"abc-123", "trace_9.f", strings.Repeat("a", 64)} {
		rec, seen := serve(t, id)
		if rec.Header().Get(httpx.RequestIDHeader) != id || seen != id {
			t.Errorf("%q was not kept: header %q, context %q", id, rec.Header().Get(httpx.RequestIDHeader), seen)
		}
	}
}

func TestUnsafeRequestIDIsReplaced(t *testing.T) {
	for _, id := range []string{"has space", "new\nline", "кириллица", strings.Repeat("a", 65), "a=b;c", `"quoted"`} {
		rec, seen := serve(t, id)
		got := rec.Header().Get(httpx.RequestIDHeader)
		if got == id || len(got) != 16 || seen != got {
			t.Errorf("%q: header %q, context %q", id, got, seen)
		}
	}
}

func TestLogRecordsCarryTheRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(httpx.LogRequestID(slog.NewTextHandler(&buf, nil))).With("service", "x")

	log.InfoContext(httpx.WithRequestID(context.Background(), "req-1"), "with id")
	log.InfoContext(context.Background(), "without id")
	log.WithGroup("g").InfoContext(httpx.WithRequestID(context.Background(), "req-2"), "grouped", "k", "v")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	if !strings.Contains(lines[0], "request_id=req-1") || !strings.Contains(lines[0], "service=x") {
		t.Errorf("line 0 = %q", lines[0])
	}
	if strings.Contains(lines[1], "request_id") {
		t.Errorf("line 1 = %q", lines[1])
	}
	if !strings.Contains(lines[2], "request_id=req-2") && !strings.Contains(lines[2], "g.request_id=req-2") {
		t.Errorf("line 2 = %q", lines[2])
	}
}

func TestAccessLogShowsTheRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(httpx.LogRequestID(slog.NewTextHandler(&buf, nil)))
	h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }),
		httpx.RequestID(), httpx.AccessLog(log))

	req := httptest.NewRequest(http.MethodGet, "/tea", nil)
	req.Header.Set(httpx.RequestIDHeader, "trace-42")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if line := buf.String(); !strings.Contains(line, "request_id=trace-42") || !strings.Contains(line, "status=418") {
		t.Errorf("log = %q", line)
	}
}
