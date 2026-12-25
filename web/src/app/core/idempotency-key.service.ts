import { Injectable, InjectionToken, inject } from '@angular/core';
import { CreateOrderRequest } from './order.models';

/** Inject được để test không phụ thuộc random thật. */
export const UUID_FACTORY = new InjectionToken<() => string>('UUID_FACTORY', {
  providedIn: 'root',
  factory: () => randomUuid,
});

function randomUuid(): string {
  // randomUUID chỉ có trong secure context (https/localhost); getRandomValues thì luôn có.
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

/**
 * Giữ Idempotency-Key của một lần mở form. Cung cấp ở cấp component để mỗi lần mở form có key riêng.
 * Quy tắc: cùng nội dung -> cùng key (gửi lại sau lỗi mạng an toàn); đổi nội dung hoặc đã tạo xong -> key mới.
 */
@Injectable()
export class IdempotencyKeyService {
  private readonly newUuid = inject(UUID_FACTORY);
  private key = this.newUuid();
  private lastFingerprint: string | null = null;

  get current(): string {
    return this.key;
  }

  keyFor(payload: CreateOrderRequest): string {
    const fingerprint = JSON.stringify([payload.customerId, payload.amountCents, payload.currency]);
    if (this.lastFingerprint !== null && this.lastFingerprint !== fingerprint) this.rotate();
    this.lastFingerprint = fingerprint;
    return this.key;
  }

  rotate(): void {
    this.key = this.newUuid();
    this.lastFingerprint = null;
  }
}
