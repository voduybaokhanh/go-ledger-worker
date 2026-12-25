package httpapi

import (
	"log/slog"
	"net/http"
)

// NewRouter wires routes + middleware. Unknown routes return 404 with the same error shape as the rest.
func NewRouter(repo OrderRepository, log *slog.Logger) http.Handler {
	h := &ordersHandler{repo: repo, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/orders", h.create)
	mux.HandleFunc("GET /api/orders/{id}", h.get)
	mux.HandleFunc("GET /api/orders", h.list)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "route not found", nil)
	})
	return withMiddleware(mux, log)
}
