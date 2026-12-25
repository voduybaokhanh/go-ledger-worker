import { FormControl } from '@angular/forms';
import {
  MAX_AMOUNT_CENTS,
  MAX_CUSTOMER_ID_LENGTH,
  amountCentsValidator,
  controlMessage,
  currencyValidator,
  customerIdValidator,
  fieldMessage,
} from './order-form';

const check = (v: typeof customerIdValidator, value: unknown) => v(new FormControl(value));

describe('customerIdValidator', () => {
  it('chấp nhận id hợp lệ', () => {
    expect(check(customerIdValidator, 'cust-1')).toBeNull();
  });

  it('từ chối rỗng hoặc chỉ có khoảng trắng', () => {
    expect(check(customerIdValidator, '')).toEqual({ required: true });
    expect(check(customerIdValidator, '   ')).toEqual({ required: true });
    expect(check(customerIdValidator, null)).toEqual({ required: true });
  });

  it('đếm code point như server: 64 emoji hợp lệ, 65 thì quá dài', () => {
    expect(check(customerIdValidator, '😀'.repeat(MAX_CUSTOMER_ID_LENGTH))).toBeNull();
    expect(check(customerIdValidator, '😀'.repeat(MAX_CUSTOMER_ID_LENGTH + 1))).toEqual({
      tooLong: true,
    });
  });

  it('từ chối ký tự điều khiển', () => {
    expect(check(customerIdValidator, 'a\nb')).toEqual({ controlChars: true });
  });
});

describe('amountCentsValidator', () => {
  it('chấp nhận biên 1 và MAX', () => {
    expect(check(amountCentsValidator, 1)).toBeNull();
    expect(check(amountCentsValidator, MAX_AMOUNT_CENTS)).toBeNull();
  });

  it('từ chối rỗng, không nguyên, ngoài khoảng', () => {
    expect(check(amountCentsValidator, null)).toEqual({ required: true });
    expect(check(amountCentsValidator, '')).toEqual({ required: true });
    expect(check(amountCentsValidator, 1.5)).toEqual({ notInteger: true });
    expect(check(amountCentsValidator, '12')).toEqual({ notInteger: true });
    expect(check(amountCentsValidator, 0)).toEqual({ range: true });
    expect(check(amountCentsValidator, -5)).toEqual({ range: true });
    expect(check(amountCentsValidator, MAX_AMOUNT_CENTS + 1)).toEqual({ range: true });
  });
});

describe('currencyValidator', () => {
  it('chấp nhận 3 chữ hoa', () => {
    expect(check(currencyValidator, 'USD')).toBeNull();
  });

  it('từ chối rỗng, chữ thường, sai độ dài', () => {
    expect(check(currencyValidator, '')).toEqual({ required: true });
    expect(check(currencyValidator, 'usd')).toEqual({ currencyFormat: true });
    expect(check(currencyValidator, 'US')).toEqual({ currencyFormat: true });
    expect(check(currencyValidator, 'USDX')).toEqual({ currencyFormat: true });
  });
});

describe('fieldMessage / controlMessage', () => {
  it('lỗi từ server được ưu tiên hơn lỗi validator', () => {
    expect(fieldMessage('currency', { required: true, server: 'unsupported' })).toBe('unsupported');
  });

  it('không có lỗi hoặc key lạ thì trả null', () => {
    expect(fieldMessage('currency', null)).toBeNull();
    expect(fieldMessage('currency', { nope: true })).toBeNull();
  });

  it('chỉ hiện lỗi sau khi control được chạm', () => {
    const c = new FormControl('', currencyValidator);
    expect(controlMessage('currency', c)).toBeNull();
    c.markAsTouched();
    expect(controlMessage('currency', c)).toBe('Currency is required.');
  });
});
