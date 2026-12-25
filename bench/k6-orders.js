// REST API load: each iteration POSTs 1 order (fresh Idempotency-Key) then GETs the list.
// Run (server on :8080):
//   docker run --rm --network host -v "$PWD/bench:/bench" grafana/k6:0.55.0 run /bench/k6-orders.js
// Change the load: -e VUS=10 -e DURATION=30s -e BASE_URL=http://127.0.0.1:8080
import http from "k6/http";
import { check } from "k6";

const BASE = __ENV.BASE_URL || "http://127.0.0.1:8080";

export const options = {
  vus: Number(__ENV.VUS || 10),
  duration: __ENV.DURATION || "30s",
  thresholds: {
    http_req_failed: ["rate<0.01"],
    http_req_duration: ["p(95)<500"],
  },
};

export default function () {
  const key = `k6-${__VU}-${__ITER}-${Date.now()}`;
  const created = http.post(
    `${BASE}/api/orders`,
    JSON.stringify({
      customerId: `k6-${__VU}`,
      amountCents: 1999,
      currency: "USD",
    }),
    {
      headers: { "Content-Type": "application/json", "Idempotency-Key": key },
      tags: { name: "POST /api/orders" },
    },
  );
  check(created, { "create 201": (r) => r.status === 201 });

  const list = http.get(`${BASE}/api/orders?page=1&pageSize=20`, {
    tags: { name: "GET /api/orders" },
  });
  check(list, { "list 200": (r) => r.status === 200 });
}
