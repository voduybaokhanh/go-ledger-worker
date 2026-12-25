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
  it('gửi lại cùng nội dung thì giữ nguyên key', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    expect(s.keyFor(order(100))).toBe(first);
  });

  it('đổi nội dung thì sang key mới', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    expect(s.keyFor(order(200))).not.toBe(first);
  });

  it('rotate sau khi tạo xong cho key mới, kể cả khi nội dung giữ nguyên', () => {
    const s = setup();
    const first = s.keyFor(order(100));
    s.rotate();
    expect(s.keyFor(order(100))).not.toBe(first);
  });
});
