import { TestBed } from '@angular/core/testing';
import { IdempotencyKeyService, UUID_FACTORY } from './idempotency-key.service';
import { CreateOrderRequest } from './order.models';

const order = (amountCents: number): CreateOrderRequest => ({
  customerId: 'c1',
  amountCents,
  currency: 'USD',
});

function setup() {
  let n = 0;
  TestBed.configureTestingModule({
    providers: [IdempotencyKeyService, { provide: UUID_FACTORY, useValue: () => `key-${++n}` }],
  });
  return TestBed.inject(IdempotencyKeyService);
}

describe('IdempotencyKeyService', () => {
  it('keeps the key when the same content is resent', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    expect(s.keyFor(order(100))).toBe(first);
  });

  it('uses a new key when the content changes', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    expect(s.keyFor(order(200))).not.toBe(first);
  });

  it('rotate after a successful create gives a new key, even when the content is unchanged', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    s.rotate();
    expect(s.keyFor(order(100))).not.toBe(first);
  });
});
