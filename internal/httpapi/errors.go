// Package httpapi là tầng HTTP: parse + validate input, gọi repo, định dạng phản hồi.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Mã lỗi ổn định cho client; message chỉ để người đọc.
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
		// Chỉ xảy ra khi DTO sai kiểu: lỗi lập trình, không phải input.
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

// writeInternal log lỗi đầy đủ phía server, client chỉ nhận thông báo chung.
// Client tự ngắt kết nối (context.Canceled) không phải lỗi của server nên chỉ log Debug,
// tránh nhiễu cảnh báo; response vẫn ghi cho đủ luồng dù không còn ai đọc.
func writeInternal(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if errors.Is(err, context.Canceled) {
		log.Debug("client canceled request", "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusInternalServerError, codeInternal, internalErrorMsg, nil)
		return
	}
	log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, codeInternal, internalErrorMsg, nil)
}
