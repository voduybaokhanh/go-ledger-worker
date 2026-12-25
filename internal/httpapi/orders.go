package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
)

const (
	maxBodyBytes       = 1 << 20
	maxIdempotencyKey  = 255
	maxCustomerIDRunes = 64
	// 100 million currency units (10^10 cents): a cap against typos that still fits in int64.
	maxAmountCents  = 10_000_000_000
	defaultPage     = 1
	defaultPageSize = 20
	maxPageSize     = 100
)

var validStatuses = map[string]bool{"PENDING": true, "PROCESSED": true, "FAILED": true}

// OrderRepository declares on the consumer side exactly what the handler needs; *store.OrderRepo satisfies it.
type OrderRepository interface {
	CreateOrder(ctx context.Context, in store.CreateOrderInput) (store.Order, bool, error)
	GetOrder(ctx context.Context, id string) (store.Order, error)
	ListOrders(ctx context.Context, p store.ListParams) ([]store.Order, int, error)
}

type ordersHandler struct {
	repo OrderRepository
	log  *slog.Logger
}

type createOrderRequest struct {
	CustomerID  string `json:"customerId"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
}

type orderResponse struct {
	ID          string    `json:"id"`
	CustomerID  string    `json:"customerId"`
	AmountCents int64     `json:"amountCents"`
	Currency    string    `json:"currency"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type pagination struct {
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	TotalItems int `json:"totalItems"`
	TotalPages int `json:"totalPages"`
}

type listResponse struct {
	Data       []orderResponse `json:"data"`
	Pagination pagination      `json:"pagination"`
}

func toResponse(o store.Order) orderResponse {
	return orderResponse{ID: o.ID, CustomerID: o.CustomerID, AmountCents: o.AmountCents,
		Currency: o.Currency, Status: o.Status, CreatedAt: o.CreatedAt.UTC(), UpdatedAt: o.UpdatedAt.UTC()}
}

func (h *ordersHandler) create(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if n := len(key); n < 1 || n > maxIdempotencyKey {
		writeError(w, http.StatusBadRequest, codeValidation,
			"Idempotency-Key header is required (1-255 characters)", nil)
		return
	}

	req, err := decodeCreateRequest(w, r)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, codeValidation, "request body too large", nil)
			return
		}
		// Do not return err.Error(): encoding/json messages leak internal Go struct/type names.
		writeError(w, http.StatusUnprocessableEntity, codeValidation,
			"body must be a single JSON object with only customerId, amountCents and currency", nil)
		return
	}
	if problems := validateCreate(req); len(problems) > 0 {
		writeError(w, http.StatusUnprocessableEntity, codeValidation, "validation failed", problems)
		return
	}

	hash, err := requestHash(req)
	if err != nil {
		writeInternal(w, r, h.log, err)
		return
	}
	order, created, err := h.repo.CreateOrder(r.Context(), store.CreateOrderInput{
		IdempotencyKey: key, RequestHash: hash,
		CustomerID: req.CustomerID, AmountCents: req.AmountCents, Currency: req.Currency,
	})
	switch {
	case errors.Is(err, store.ErrIdempotencyKeyReused):
		writeError(w, http.StatusUnprocessableEntity, codeKeyReused,
			"Idempotency-Key was already used with a different payload", nil)
	case err != nil:
		writeInternal(w, r, h.log, err)
	case created:
		writeJSON(w, http.StatusCreated, toResponse(order))
	default:
		writeJSON(w, http.StatusOK, toResponse(order))
	}
}

func (h *ordersHandler) get(w http.ResponseWriter, r *http.Request) {
	order, err := h.repo.GetOrder(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, "order not found", nil)
	case err != nil:
		writeInternal(w, r, h.log, err)
	default:
		writeJSON(w, http.StatusOK, toResponse(order))
	}
}

func (h *ordersHandler) list(w http.ResponseWriter, r *http.Request) {
	params, problems := parseListQuery(r.URL.Query())
	if len(problems) > 0 {
		writeError(w, http.StatusUnprocessableEntity, codeValidation, "validation failed", problems)
		return
	}
	orders, total, err := h.repo.ListOrders(r.Context(), params)
	if err != nil {
		writeInternal(w, r, h.log, err)
		return
	}
	data := make([]orderResponse, len(orders))
	for i, o := range orders {
		data[i] = toResponse(o)
	}
	writeJSON(w, http.StatusOK, listResponse{Data: data, Pagination: pagination{
		Page: params.Page, PageSize: params.PageSize, TotalItems: total,
		TotalPages: (total + params.PageSize - 1) / params.PageSize,
	}})
}

// decodeCreateRequest forces the body to be exactly one JSON object, no unknown fields, at most 1MB.
func decodeCreateRequest(w http.ResponseWriter, r *http.Request) (createOrderRequest, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	var req createOrderRequest
	if err := dec.Decode(&req); err != nil {
		return req, err
	}
	// A second Decode must hit EOF; anything else (a second object, garbage) makes the body invalid.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("body must contain a single JSON object")
		}
		return req, err
	}
	return req, nil
}

func validateCreate(req createOrderRequest) map[string]string {
	p := map[string]string{}
	// Control characters are rejected because NUL makes Postgres reject the text (a 500 error) and \n pollutes logs.
	if n := utf8.RuneCountInString(req.CustomerID); strings.TrimSpace(req.CustomerID) == "" || n > maxCustomerIDRunes ||
		strings.IndexFunc(req.CustomerID, unicode.IsControl) >= 0 {
		p["customerId"] = "must be 1-64 characters, not blank, without control characters"
	}
	if req.AmountCents <= 0 || req.AmountCents > maxAmountCents {
		p["amountCents"] = "must be greater than 0 and at most " + strconv.Itoa(maxAmountCents)
	}
	if !isUpperAlpha3(req.Currency) {
		p["currency"] = "must be exactly 3 uppercase letters A-Z"
	}
	return p
}

func isUpperAlpha3(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// requestHash hashes the re-marshaled decoded struct: the client's key order/whitespace
// does not matter, and fields newly added to the struct automatically enter the hash.
func requestHash(req createOrderRequest) (string, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(req); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

func parseListQuery(q url.Values) (store.ListParams, map[string]string) {
	p := map[string]string{}
	params := store.ListParams{Page: defaultPage, PageSize: defaultPageSize}

	if v := q.Get("page"); q.Has("page") {
		if n, err := strconv.Atoi(v); err != nil || n < 1 {
			p["page"] = "must be an integer >= 1"
		} else {
			params.Page = n
		}
	}
	if v := q.Get("pageSize"); q.Has("pageSize") {
		if n, err := strconv.Atoi(v); err != nil || n < 1 || n > maxPageSize {
			p["pageSize"] = "must be an integer between 1 and 100"
		} else {
			params.PageSize = n
		}
	}
	if v := q.Get("status"); v != "" {
		if !validStatuses[v] {
			p["status"] = "must be one of PENDING, PROCESSED, FAILED"
		} else {
			params.Status = v
		}
	}
	return params, p
}
