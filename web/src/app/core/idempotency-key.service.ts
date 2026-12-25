import { Injectable, InjectionToken, inject } from '@angular/core';
import { CreateOrderRequest } from './order.models';

/** Injectable so tests do not depend on real randomness. */
export const UUID_FACTORY = new InjectionToken<() => string>('UUID_FACTORY', {
  providedIn: 'root',
  factory: () => randomUuid,
});

function randomUuid(): string {
  // randomUUID exists only in a secure context (https/localhost); getRandomValues is always available.
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

/**
 * Holds the Idempotency-Key for one opening of the form. Provided at component level so each opening of the form gets its own key.
 * Rule: same content -> same key (resending after a network error is safe); changed content or already created -> new key.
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
