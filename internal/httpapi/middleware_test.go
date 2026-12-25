package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func newLogger(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

func TestRecoverTurnsPanicInto500AndLogs(t *testing.T) {
	logs := &strings.Builder{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("kaboom-internal") })
	h := withMiddleware(mux, newLogger(logs))

	rec := do(h, http.MethodGet, "/boom", "", nil)
	assertError(t, rec, http.StatusInternalServerError, "INTERNAL")
	if strings.Contains(rec.Body.String(), "kaboom-internal") {
		t.Fatalf("response leaks panic content: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "kaboom-internal") {
		t.Fatalf("log must record the panic: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "status=500") {
		t.Fatalf("request log must show status 500: %s", logs.String())
	}
}

func TestRequestLogHasMethodPathStatusDurationButNoBodyOrQuery(t *testing.T) {
	logs := &strings.Builder{}
	h := NewRouter(failingRepo{}, newLogger(logs))

	postOrder(h, "secret-idem-key", `{"customerId":"SENSITIVE-CUST","amountCents":1,"currency":"USD"}`)
	do(h, http.MethodGet, "/healthz?token=abc123", "", nil)

	out := logs.String()
	for _, want := range []string{"method=POST", "path=/api/orders", "status=500", "method=GET", "path=/healthz", "status=200", "duration="} {
		if !strings.Contains(out, want) {
			t.Fatalf("log is missing %q: %s", want, out)
		}
	}
	for _, leak := range []string{"SENSITIVE-CUST", "secret-idem-key", "abc123"} {
		if strings.Contains(out, leak) {
			t.Fatalf("log leaks %q: %s", leak, out)
		}
	}
}

func TestHealthzAndUnknownRoutes(t *testing.T) {
	h := NewRouter(failingRepo{}, newLogger(io.Discard))
	if rec := do(h, http.MethodGet, "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz=%d", rec.Code)
	}
	assertError(t, do(h, http.MethodGet, "/nope", "", nil), http.StatusNotFound, "NOT_FOUND")
}
