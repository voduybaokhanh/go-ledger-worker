// Package httpapi is the HTTP layer: parse + validate input, call the repo, format the response.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Stable error codes for clients; the message is for humans only.
const (
	codeValidation   = "VALIDATION_ERROR"
	codeNotFound     = "NOT_FOUND"
	codeKeyReused    = "IDEMPOTENCY_KEY_REUSED"
	codeInternal     = "INTERNAL"
	internalErrorMsg = "internal server error"
)

type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		// Only happens when the DTO has a wrong type: a programming error, not bad input.
		slog.Error("marshal response", "err", err)
		status, body = http.StatusInternalServerError,
			[]byte(`{"error":{"code":"`+codeInternal+`","message":"`+internalErrorMsg+`"}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, errorBody{Error: errorPayload{Code: code, Message: message, Details: details}})
}

// writeInternal logs the full error server-side; the client only gets a generic message.
// A client that disconnects on its own (context.Canceled) is not a server fault, so it is only logged at Debug
// to avoid noisy warnings; the response is still written to complete the flow even though nobody reads it.
func writeInternal(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if errors.Is(err, context.Canceled) {
		log.Debug("client canceled request", "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusInternalServerError, codeInternal, internalErrorMsg, nil)
		return
	}
	log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, codeInternal, internalErrorMsg, nil)
}
