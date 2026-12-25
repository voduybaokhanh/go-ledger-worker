// Khớp contract của internal/httpapi/orders.go. amountCents luôn là số nguyên (đơn vị nhỏ nhất).
export type OrderStatus = 'PENDING' | 'PROCESSED' | 'FAILED';

export const ORDER_STATUSES: readonly OrderStatus[] = ['PENDING', 'PROCESSED', 'FAILED'];

export interface Order {
  id: string;
  customerId: string;
  amountCents: number;
  currency: string;
  status: OrderStatus;
  createdAt: string;
  updatedAt: string;
}

export interface Pagination {
  page: number;
  pageSize: number;
  totalItems: number;
  totalPages: number;
}

export interface OrderPage {
  data: Order[];
  pagination: Pagination;
}

export interface CreateOrderRequest {
  customerId: string;
  amountCents: number;
  currency: string;
}

/** replay = true khi server trả 200: Idempotency-Key đã có, đơn cũ được trả lại. */
export interface CreateOrderResult {
  order: Order;
  replay: boolean;
}

export interface ListQuery {
  page: number;
  pageSize: number;
  status: OrderStatus | null;
}
