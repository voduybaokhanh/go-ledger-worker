// Matches the contract of internal/httpapi/orders.go. amountCents is always an integer (smallest currency unit).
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

/** replay = true when the server returns 200: the Idempotency-Key already exists and the original order is returned. */
export interface CreateOrderResult {
  order: Order;
  replay: boolean;
}

export interface ListQuery {
  page: number;
  pageSize: number;
  status: OrderStatus | null;
}
