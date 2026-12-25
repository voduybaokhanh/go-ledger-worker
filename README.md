# go-ledger-worker

REST API tạo đơn hàng (idempotent) + worker xử lý bất đồng bộ theo mẫu transactional outbox, Go + PostgreSQL. Worker chạy cùng process với HTTP server.

## Luồng đơn hàng

```mermaid
flowchart TD
  A[Khách gửi POST /api/orders<br/>kèm Idempotency-Key] --> B{Header và body hợp lệ?}
  B -- Không --> B1[Trả 400 hoặc 422]
  B -- Có --> C{Key đã dùng trước đó?}
  C -- Có, nội dung khác --> C1[Trả 422 key bị dùng lại]
  C -- Có, nội dung giống --> C2[Trả 200 đơn cũ]
  C -- Chưa --> D[Ghi đơn PENDING và sự kiện outbox<br/>cùng một transaction]
  D --> E[Trả 201 đơn mới]
  D --> F[Worker nhận sự kiện đến hạn]
  F --> G[Xử lý sự kiện]
  G -- Thành công --> H[Sự kiện DONE, đơn PROCESSED]
  G -- Lỗi, còn lượt thử --> I[Hẹn thử lại sau backoff]
  I --> F
  G -- Lỗi, hết lượt thử --> J[Sự kiện DEAD, đơn FAILED]
```

Đơn và sự kiện `order.created` luôn cùng sinh hoặc cùng không sinh. Giao hàng là at-least-once nên handler phải idempotent. Handler hiện tại là `SimulatedHandler` (giả lập, không gọi hệ thống ngoài).

## Trạng thái

Sự kiện outbox:

```mermaid
stateDiagram-v2
  [*] --> PENDING: đơn được tạo
  PENDING --> PROCESSING: worker nhận, lease 30s
  PROCESSING --> DONE: handler thành công
  PROCESSING --> PENDING: handler lỗi, hẹn lại sau backoff
  PROCESSING --> DEAD: lỗi ở lượt cuối hoặc lease hết hạn quá số lượt
  PROCESSING --> PROCESSING: lease hết hạn, worker khác nhận lại
  DONE --> [*]
  DEAD --> [*]
```

Mỗi lần nhận tăng `attempts`; chỉ worker còn giữ đúng `attempts` mới chốt được kết quả (nếu mất lease thì kết quả bị bỏ).

Đơn hàng:

```mermaid
stateDiagram-v2
  [*] --> PENDING: tạo đơn
  PENDING --> PROCESSED: sự kiện DONE
  PENDING --> FAILED: sự kiện DEAD
  PROCESSED --> [*]
  FAILED --> [*]
```

Trạng thái đơn đổi cùng transaction với trạng thái sự kiện.

## Chạy

Yêu cầu: Go 1.25+, PostgreSQL.

```bash
# Server không đọc file .env: export biến vào shell (danh sách ở .env.example).
export DATABASE_URL='postgres://ledger:ledger@localhost:5432/ledger?sslmode=disable'
go run ./cmd/server
```

Migrate chạy tự động khi server khởi động (file `internal/store/migrations/*.sql`, nhúng vào binary), không có lệnh migrate riêng.

| Biến                   | Mặc định   | Ghi chú                                 |
| ---------------------- | ---------- | --------------------------------------- |
| `DATABASE_URL`         | (bắt buộc) |                                         |
| `HTTP_ADDR`            | `:8080`    |                                         |
| `WORKER_CONCURRENCY`   | `4`        | 1 đến giới hạn trong code               |
| `WORKER_MAX_ATTEMPTS`  | `5`        | 1 đến 100                               |
| `WORKER_POLL_INTERVAL` | `200ms`    |                                         |
| `WORKER_LEASE`         | `30s`      |                                         |
| `TEST_DATABASE_URL`    | (trống)    | chỉ cho test, trống thì test DB tự skip |

Endpoint: `GET /healthz`, `POST /api/orders` (header `Idempotency-Key`, body `customerId`, `amountCents`, `currency`), `GET /api/orders/{id}`, `GET /api/orders` (query `page`, `pageSize`, `status`).

## Test

```bash
go test ./...                       # test DB tự skip nếu thiếu TEST_DATABASE_URL
export TEST_DATABASE_URL='postgres://ledger:ledger@127.0.0.1:5433/ledger?sslmode=disable'
go test ./...                       # chạy cả integration test (mỗi test một schema riêng)
go test ./internal/worker -run '^$' -bench WorkerThroughput -benchtime 3x
```

## Web (Angular)

```bash
cd web
npm install
npm start    # ng serve; proxy /api và /healthz tới http://127.0.0.1:8080
npm test -- --watch=false   # vitest, không cần backend
npm run e2e                 # playwright (dùng Chrome cài sẵn), cần Go server ở :8080
```

Cần chạy Go server trước ở `:8080`.

## Kết quả đo

Máy: Intel i3-7020U 4 core, 11GB RAM. Code đo: commit `c207a95`. Postgres 512MB trong Docker (`127.0.0.1:5433`), Go server, k6 và Postgres cùng chạy trên một máy nên tranh CPU với nhau.

**Worker** (`BenchmarkWorkerThroughput`, handler giả lập không độ trễ):

| Concurrency | jobs/s |
| ----------- | ------ |
| 1           | 172.2  |
| 4           | 416.2  |
| 16          | 525.5  |

**HTTP** (k6 0.55.0 qua Docker, `bench/k6-orders.js`, mỗi vòng 1 `POST /api/orders` + 1 `GET /api/orders`): 10 VU, 30s, worker chạy cùng process.

| Chỉ số                  | Giá trị               |
| ----------------------- | --------------------- |
| Tổng request            | 15518 (516.8 req/s)   |
| p95 `http_req_duration` | 33.59ms (gộp POST+GET) |
| Lỗi                     | 0 / 15518             |

**Test** (`go test -race -cover -count=1 -v ./...` với Postgres):

| Gói                | Coverage |
| ------------------ | -------- |
| `internal/config`  | 100.0%   |
| `internal/httpapi` | 92.6%    |
| `internal/store`   | 77.6%    |
| `internal/worker`  | 94.6%    |

- Go: 53 test cấp cao (80 subtest), 0 fail, 0 skip.
- Web: `ng test` 19 pass; Playwright e2e 3 pass; `ng build` xanh.

Giới hạn: một lần đo, một máy, không lặp lại để lấy trung bình; k6 chỉ 10 VU nên chưa tìm ngưỡng bão hòa; số worker là handler giả lập, không phản ánh handler thật có I/O; DB thử nghiệm có sẵn ít dữ liệu; `p95` là gộp hai endpoint. Không có CI (GitHub free hết quota): test chạy tay.
