package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
)

type orderJSON struct {
	ID          string `json:"id"`
	CustomerID  string `json:"customerId"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
	Status      string `json:"status"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type listJSON struct {
	Data       []orderJSON `json:"data"`
	Pagination struct {
		Page       int `json:"page"`
		PageSize   int `json:"pageSize"`
		TotalItems int `json:"totalItems"`
		TotalPages int `json:"totalPages"`
	} `json:"pagination"`
}

func TestCreateGetListHappyPath(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := postOrder(h, "k1", validBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	created := decode[orderJSON](t, rec)
	if created.ID == "" || created.CustomerID != "cust-1" || created.AmountCents != 1500 ||
		created.Currency != "USD" || created.Status != "PENDING" || created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatalf("unexpected order %+v", created)
	}

	got := do(h, http.MethodGet, "/api/orders/"+created.ID, "", nil)
	if got.Code != http.StatusOK || decode[orderJSON](t, got) != created {
		t.Fatalf("get status=%d body=%s", got.Code, got.Body.String())
	}

	list := do(h, http.MethodGet, "/api/orders", "", nil)
	l := decode[listJSON](t, list)
	if list.Code != http.StatusOK || len(l.Data) != 1 || l.Data[0] != created ||
		l.Pagination.Page != 1 || l.Pagination.PageSize != 20 || l.Pagination.TotalItems != 1 || l.Pagination.TotalPages != 1 {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}
}

func TestReplaySameKeyAndPayloadReturnsOriginalWith200(t *testing.T) {
	h, _ := newTestHandler(t)
	first := decode[orderJSON](t, postOrder(h, "k1", validBody))

	// Cùng nội dung, khác thứ tự key và whitespace: hash canonical phải khớp.
	reordered := ` { "currency" : "USD", "amountCents": 1500,
	  "customerId":"cust-1" } `
	rec := postOrder(h, "k1", reordered)
	if rec.Code != http.StatusOK {
		t.Fatalf("replay status=%d body=%s", rec.Code, rec.Body.String())
	}
	if again := decode[orderJSON](t, rec); again != first {
		t.Fatalf("replay %+v != first %+v", again, first)
	}
	if total := decode[listJSON](t, do(h, http.MethodGet, "/api/orders", "", nil)).Pagination.TotalItems; total != 1 {
		t.Fatalf("totalItems=%d want 1", total)
	}
}

func TestSameKeyDifferentPayloadIsRejected(t *testing.T) {
	h, _ := newTestHandler(t)
	postOrder(h, "k1", validBody)
	rec := postOrder(h, "k1", `{"customerId":"cust-1","amountCents":9999,"currency":"USD"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED")
}

func TestIdempotencyKeyHeader(t *testing.T) {
	h, _ := newTestHandler(t)
	cases := map[string]struct {
		headers map[string]string
		status  int
	}{
		"thiếu header":       {nil, http.StatusBadRequest},
		"header rỗng":        {map[string]string{"Idempotency-Key": ""}, http.StatusBadRequest},
		"dài 256 ký tự":      {map[string]string{"Idempotency-Key": strings.Repeat("a", 256)}, http.StatusBadRequest},
		"dài đúng 255 ký tự": {map[string]string{"Idempotency-Key": strings.Repeat("a", 255)}, http.StatusCreated},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rec := do(h, http.MethodPost, "/api/orders", validBody, c.headers)
			if rec.Code != c.status {
				t.Fatalf("status=%d want %d body=%s", rec.Code, c.status, rec.Body.String())
			}
			if c.status == http.StatusBadRequest {
				assertError(t, rec, http.StatusBadRequest, "VALIDATION_ERROR")
			}
		})
	}
}

func TestCreateValidation(t *testing.T) {
	h, _ := newTestHandler(t)
	cases := map[string]string{
		"customerId rỗng":                  `{"customerId":"","amountCents":100,"currency":"USD"}`,
		"customerId toàn khoảng trắng":     `{"customerId":"   ","amountCents":100,"currency":"USD"}`,
		"customerId thiếu":                 `{"amountCents":100,"currency":"USD"}`,
		"customerId dài 65":                `{"customerId":"` + strings.Repeat("a", 65) + `","amountCents":100,"currency":"USD"}`,
		"amount bằng 0":                    `{"customerId":"c","amountCents":0,"currency":"USD"}`,
		"amount âm":                        `{"customerId":"c","amountCents":-5,"currency":"USD"}`,
		"amount vượt giới hạn":             `{"customerId":"c","amountCents":10000000001,"currency":"USD"}`,
		"customerId chứa NUL":              `{"customerId":"a\u0000b","amountCents":100,"currency":"USD"}`,
		"customerId chứa ký tự điều khiển": `{"customerId":"a\nb","amountCents":100,"currency":"USD"}`,
		"amount thiếu":                     `{"customerId":"c","currency":"USD"}`,
		"amount là chuỗi":                  `{"customerId":"c","amountCents":"100","currency":"USD"}`,
		"amount là số thực":                `{"customerId":"c","amountCents":10.5,"currency":"USD"}`,
		"currency chữ thường":              `{"customerId":"c","amountCents":100,"currency":"usd"}`,
		"currency 2 ký tự":                 `{"customerId":"c","amountCents":100,"currency":"US"}`,
		"currency 4 ký tự":                 `{"customerId":"c","amountCents":100,"currency":"USDX"}`,
		"currency có chữ số":               `{"customerId":"c","amountCents":100,"currency":"U5D"}`,
		"currency thiếu":                   `{"customerId":"c","amountCents":100}`,
		"field lạ":                         `{"customerId":"c","amountCents":100,"currency":"USD","status":"PROCESSED"}`,
		"JSON rác":                         `{not json`,
		"body rỗng":                        ``,
		"không phải object":                `[1,2]`,
		"hai object liền nhau":             validBody + validBody,
		"rác sau object":                   validBody + ` trailing`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			assertError(t, postOrder(h, "k-"+name, body), http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		})
	}
	// Không đơn nào được tạo từ các request lỗi.
	if total := decode[listJSON](t, do(h, http.MethodGet, "/api/orders", "", nil)).Pagination.TotalItems; total != 0 {
		t.Fatalf("totalItems=%d want 0", total)
	}
}

func TestCreateBodyBoundaries(t *testing.T) {
	h, _ := newTestHandler(t)

	tooBig := `{"customerId":"c","amountCents":100,"currency":"USD","pad":"` + strings.Repeat("x", 1<<20) + `"}`
	assertError(t, postOrder(h, "big", tooBig), http.StatusRequestEntityTooLarge, "VALIDATION_ERROR")

	edge := do(h, http.MethodPost, "/api/orders",
		`{"customerId":"`+strings.Repeat("a", 64)+`","amountCents":10000000000,"currency":"ZZZ"}`,
		map[string]string{"Idempotency-Key": "edge"})
	if edge.Code != http.StatusCreated {
		t.Fatalf("giá trị biên hợp lệ bị từ chối: status=%d body=%s", edge.Code, edge.Body.String())
	}
}

func TestGetOrderNotFound(t *testing.T) {
	h, _ := newTestHandler(t)
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-uuid"} {
		assertError(t, do(h, http.MethodGet, "/api/orders/"+id, "", nil), http.StatusNotFound, "NOT_FOUND")
	}
}

func TestListPagination(t *testing.T) {
	h, _ := newTestHandler(t)
	for i := 0; i < 5; i++ {
		if rec := postOrder(h, fmt.Sprintf("k%d", i), validBody); rec.Code != http.StatusCreated {
			t.Fatalf("seed %d: %d", i, rec.Code)
		}
	}

	cases := []struct {
		query              string
		wantLen, wantPages int
		wantPage, wantSize int
	}{
		{"?pageSize=2&page=1", 2, 3, 1, 2},
		{"?pageSize=2&page=3", 1, 3, 3, 2},
		{"?pageSize=2&page=4", 0, 3, 4, 2}, // vượt trang cuối: data rỗng, không lỗi
		{"?pageSize=100", 5, 1, 1, 100},
		{"?pageSize=1", 1, 5, 1, 1},
		{"?status=PENDING&pageSize=10", 5, 1, 1, 10},
		{"?status=PROCESSED", 0, 0, 1, 20},
	}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			rec := do(h, http.MethodGet, "/api/orders"+c.query, "", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), `"data":null`) {
				t.Fatalf("data phải là [] chứ không phải null: %s", rec.Body.String())
			}
			l := decode[listJSON](t, rec)
			if len(l.Data) != c.wantLen || l.Pagination.TotalPages != c.wantPages ||
				l.Pagination.Page != c.wantPage || l.Pagination.PageSize != c.wantSize {
				t.Fatalf("got len=%d %+v", len(l.Data), l.Pagination)
			}
		})
	}
}

func TestListRejectsInvalidQuery(t *testing.T) {
	h, _ := newTestHandler(t)
	for _, q := range []string{"?page=0", "?page=-1", "?page=abc", "?pageSize=0", "?pageSize=101", "?pageSize=x", "?status=BOGUS", "?status=pending"} {
		t.Run(q, func(t *testing.T) {
			assertError(t, do(h, http.MethodGet, "/api/orders"+q, "", nil), http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		})
	}
}

// failingRepo mô phỏng lỗi hạ tầng; chỉ có ở test vì không có cách ép repo thật
// trả lỗi chứa chi tiết SQL một cách ổn định.
type failingRepo struct{}

var errInternalDetail = errors.New(`pq: relation "orders" does not exist (SELECT secret_column FROM orders)`)

func (failingRepo) CreateOrder(context.Context, store.CreateOrderInput) (store.Order, bool, error) {
	return store.Order{}, false, errInternalDetail
}
func (failingRepo) GetOrder(context.Context, string) (store.Order, error) {
	return store.Order{}, errInternalDetail
}
func (failingRepo) ListOrders(context.Context, store.ListParams) ([]store.Order, int, error) {
	return nil, 0, errInternalDetail
}

func TestRepoFailureReturns500WithoutLeakingInternals(t *testing.T) {
	logs := &strings.Builder{}
	h := NewRouter(failingRepo{}, newLogger(logs))

	reqs := map[string]*httptest.ResponseRecorder{
		"create": postOrder(h, "k", validBody),
		"get":    do(h, http.MethodGet, "/api/orders/00000000-0000-0000-0000-000000000000", "", nil),
		"list":   do(h, http.MethodGet, "/api/orders", "", nil),
	}
	for name, rec := range reqs {
		t.Run(name, func(t *testing.T) {
			assertError(t, rec, http.StatusInternalServerError, "INTERNAL")
			for _, leak := range []string{"secret_column", "pq:", "SELECT", "orders"} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Fatalf("response lộ %q: %s", leak, rec.Body.String())
				}
			}
		})
	}
	if !strings.Contains(logs.String(), "secret_column") {
		t.Fatalf("log nội bộ phải giữ lỗi gốc, got: %s", logs.String())
	}
}

func TestDecodeErrorsDoNotLeakGoInternals(t *testing.T) {
	h, _ := newTestHandler(t)
	for _, body := range []string{`{"customerId":"c","amountCents":"x","currency":"USD"}`, `{"nope":1}`, `{bad`} {
		rec := postOrder(h, "k", body)
		assertError(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		for _, leak := range []string{"createOrderRequest", "Go struct", "int64", "json:"} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Fatalf("response lộ %q: %s", leak, rec.Body.String())
			}
		}
	}
}

func TestTimestampsAreUTC(t *testing.T) {
	h, _ := newTestHandler(t)
	o := decode[orderJSON](t, postOrder(h, "k", validBody))
	if !strings.HasSuffix(o.CreatedAt, "Z") || !strings.HasSuffix(o.UpdatedAt, "Z") {
		t.Fatalf("timestamps phải là UTC: %+v", o)
	}
}

// canceledRepo mô phỏng client ngắt kết nối giữa chừng: pgx trả lỗi bọc context.Canceled.
type canceledRepo struct{ failingRepo }

func (canceledRepo) GetOrder(context.Context, string) (store.Order, error) {
	return store.Order{}, fmt.Errorf("store: get order: %w", context.Canceled)
}

func TestClientCancelIsNotLoggedAsError(t *testing.T) {
	logs := &strings.Builder{}
	h := NewRouter(canceledRepo{}, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	do(h, http.MethodGet, "/api/orders/00000000-0000-0000-0000-000000000000", "", nil)

	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("client cancel không được log ở mức ERROR: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "client canceled request") {
		t.Fatalf("vẫn phải có dấu vết ở mức Debug: %s", logs.String())
	}
}
