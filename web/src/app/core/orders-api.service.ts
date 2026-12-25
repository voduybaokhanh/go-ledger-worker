import { HttpClient, HttpParams } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable, map, timeout } from 'rxjs';
import { CreateOrderRequest, CreateOrderResult, ListQuery, Order, OrderPage } from './order.models';

const BASE = '/api/orders';
const CREATE_TIMEOUT_MS = 15_000;

/** Điểm duy nhất gọi HttpClient tới /api/orders. */
@Injectable({ providedIn: 'root' })
export class OrdersApi {
  private readonly http = inject(HttpClient);

  create(idempotencyKey: string, body: CreateOrderRequest): Observable<CreateOrderResult> {
    return this.http
      .post<Order>(BASE, body, {
        headers: { 'Idempotency-Key': idempotencyKey },
        observe: 'response',
      })
      .pipe(
        timeout(CREATE_TIMEOUT_MS),
        // Body luôn có khi 200/201; null chỉ khi server sai contract.
        map((res) => ({ order: res.body as Order, replay: res.status === 200 })),
      );
  }

  get(id: string): Observable<Order> {
    return this.http.get<Order>(`${BASE}/${encodeURIComponent(id)}`);
  }

  list(q: ListQuery): Observable<OrderPage> {
    let params = new HttpParams().set('page', q.page).set('pageSize', q.pageSize);
    if (q.status) params = params.set('status', q.status);
    return this.http.get<OrderPage>(BASE, { params });
  }
}
