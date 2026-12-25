# go-ledger-worker

Idempotent order-creation REST API + an asynchronous worker using the transactional outbox pattern, Go + PostgreSQL. The worker runs in the same process as the HTTP server.

## Order flow

```mermaid
flowchart TD
  A[Client sends POST /api/orders<br/>with Idempotency-Key] --> B{Header and body valid?}
  B -- No --> B1[Return 400 or 422]
  B -- Yes --> C{Key used before?}
  C -- Yes, different payload --> C1[Return 422 key reused]
  C -- Yes, same payload --> C2[Return 200 original order]
  C -- No --> D[Write PENDING order and outbox event<br/>in one transaction]
  D --> E[Return 201 new order]
  D --> F[Worker claims due event]
  F --> G[Handle event]
  G -- Success --> H[Event DONE, order PROCESSED]
  G -- Error, attempts left --> I[Schedule retry after backoff]
  I --> F
  G -- Error, no attempts left --> J[Event DEAD, order FAILED]
```

The order and its `order.created` event are always created together or not at all. Delivery is at-least-once, so the handler must be idempotent. The current handler is `SimulatedHandler` (simulated, no external system calls).

## States

Outbox event:

```mermaid
stateDiagram-v2
  [*] --> PENDING: order created
  PENDING --> PROCESSING: worker claims, 30s lease
  PROCESSING --> DONE: handler succeeds
  PROCESSING --> PENDING: handler fails, retry scheduled after backoff
  PROCESSING --> DEAD: failure on the last attempt or lease expired too many times
  PROCESSING --> PROCESSING: lease expired, another worker claims it again
  DONE --> [*]
  DEAD --> [*]
```

Each claim increments `attempts`; only the worker still holding the matching `attempts` can finalize the result (if the lease is lost the result is discarded).

Order:

```mermaid
stateDiagram-v2
  [*] --> PENDING: order created
  PENDING --> PROCESSED: event DONE
  PENDING --> FAILED: event DEAD
  PROCESSED --> [*]
  FAILED --> [*]
```

The order status changes in the same transaction as the event status.

## Run

Requirements: Go 1.25+, PostgreSQL.

```bash
# The server does not read a .env file: export the variables into the shell (list in .env.example).
export DATABASE_URL='postgres://ledger:ledger@localhost:5432/ledger?sslmode=disable'
go run ./cmd/server
```

Migrations run automatically when the server starts (`internal/store/migrations/*.sql` files, embedded in the binary); there is no separate migrate command.

| Variable               | Default    | Notes                                   |
| ---------------------- | ---------- | --------------------------------------- |
| `DATABASE_URL`         | (required) |                                         |
| `HTTP_ADDR`            | `:8080`    |                                         |
| `WORKER_CONCURRENCY`   | `4`        | 1 up to the limit in code               |
| `WORKER_MAX_ATTEMPTS`  | `5`        | 1 to 100                                |
| `WORKER_POLL_INTERVAL` | `200ms`    |                                         |
| `WORKER_LEASE`         | `30s`      |                                         |
| `TEST_DATABASE_URL`    | (empty)    | tests only; if empty, DB tests skip     |

Endpoints: `GET /healthz`, `POST /api/orders` (header `Idempotency-Key`, body `customerId`, `amountCents`, `currency`), `GET /api/orders/{id}`, `GET /api/orders` (query `page`, `pageSize`, `status`).

## Test

```bash
go test ./...                       # DB tests skip themselves if TEST_DATABASE_URL is missing
export TEST_DATABASE_URL='postgres://ledger:ledger@127.0.0.1:5433/ledger?sslmode=disable'
go test ./...                       # also runs integration tests (each test gets its own schema)
go test ./internal/worker -run '^$' -bench WorkerThroughput -benchtime 3x
```

## Web (Angular)

```bash
cd web
npm install
npm start    # ng serve; proxies /api and /healthz to http://127.0.0.1:8080
npm test -- --watch=false   # vitest, no backend needed
npm run e2e                 # playwright (uses the installed Chrome), needs the Go server on :8080
```

Start the Go server on `:8080` first.

## Measurements

Machine: Intel i3-7020U 4 cores, 11GB RAM. Measured code: commit `c207a95`. Postgres 512MB in Docker (`127.0.0.1:5433`); the Go server, k6 and Postgres all run on one machine, so they compete for CPU.

**Worker** (`BenchmarkWorkerThroughput`, simulated handler with no latency):

| Concurrency | jobs/s |
| ----------- | ------ |
| 1           | 172.2  |
| 4           | 416.2  |
| 16          | 525.5  |

**HTTP** (k6 0.55.0 via Docker, `bench/k6-orders.js`, each iteration 1 `POST /api/orders` + 1 `GET /api/orders`): 10 VUs, 30s, worker running in the same process.

| Metric                  | Value                 |
| ----------------------- | --------------------- |
| Total requests          | 15518 (516.8 req/s)   |
| p95 `http_req_duration` | 33.59ms (POST+GET combined) |
| Errors                  | 0 / 15518             |

**Tests** (`go test -race -cover -count=1 -v ./...` with Postgres):

| Package            | Coverage |
| ------------------ | -------- |
| `internal/config`  | 100.0%   |
| `internal/httpapi` | 92.6%    |
| `internal/store`   | 77.6%    |
| `internal/worker`  | 94.6%    |

- Go: 53 top-level tests (80 subtests), 0 fail, 0 skip.
- Web: `ng test` 19 pass; Playwright e2e 3 pass; `ng build` green.

Limitations: a single run on one machine, not repeated to average; k6 uses only 10 VUs so the saturation point was not found; the worker numbers use a simulated handler and do not reflect a real handler with I/O; the test DB held little data; `p95` combines two endpoints. There is no CI (GitHub free quota exhausted): tests are run by hand.
