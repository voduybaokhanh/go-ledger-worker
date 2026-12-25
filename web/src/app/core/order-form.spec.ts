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
  it('accepts a valid id', () => {
    expect(check(customerIdValidator, 'cust-1')).toBeNull();
  });

  it('rejects empty or whitespace-only', () => {
    expect(check(customerIdValidator, '')).toEqual({ required: true });
    expect(check(customerIdValidator, '   ')).toEqual({ required: true });
    expect(check(customerIdValidator, null)).toEqual({ required: true });
  });

  it('counts code points like the server: 64 emoji are valid, 65 is too long', () => {
    expect(check(customerIdValidator, '😀'.repeat(MAX_CUSTOMER_ID_LENGTH))).toBeNull();
    expect(check(customerIdValidator, '😀'.repeat(MAX_CUSTOMER_ID_LENGTH + 1))).toEqual({
      tooLong: true,
    });
  });

  it('rejects control characters', () => {
    expect(check(customerIdValidator, 'a\nb')).toEqual({ controlChars: true });
  });
});

describe('amountCentsValidator', () => {
  it('accepts the boundaries 1 and MAX', () => {
    expect(check(amountCentsValidator, 1)).toBeNull();
    expect(check(amountCentsValidator, MAX_AMOUNT_CENTS)).toBeNull();
  });

  it('rejects empty, non-integer, out of range', () => {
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
  it('accepts 3 uppercase letters', () => {
    expect(check(currencyValidator, 'USD')).toBeNull();
  });

  it('rejects empty, lowercase, wrong length', () => {
    expect(check(currencyValidator, '')).toEqual({ required: true });
    expect(check(currencyValidator, 'usd')).toEqual({ currencyFormat: true });
    expect(check(currencyValidator, 'US')).toEqual({ currencyFormat: true });
    expect(check(currencyValidator, 'USDX')).toEqual({ currencyFormat: true });
  });
});

describe('fieldMessage / controlMessage', () => {
  it('server error takes priority over the validator error', () => {
    expect(fieldMessage('currency', { required: true, server: 'unsupported' })).toBe('unsupported');
  });

  it('returns null when there is no error or the key is unknown', () => {
    expect(fieldMessage('currency', null)).toBeNull();
    expect(fieldMessage('currency', { nope: true })).toBeNull();
  });

  it('shows the error only after the control is touched', () => {
    const c = new FormControl('', currencyValidator);
    expect(controlMessage('currency', c)).toBeNull();
    c.markAsTouched();
    expect(controlMessage('currency', c)).toBe('Currency is required.');
  });
});
