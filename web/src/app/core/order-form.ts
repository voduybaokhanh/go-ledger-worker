import { AbstractControl, ValidationErrors, ValidatorFn } from '@angular/forms';

// Kept in sync with internal/httpapi/orders.go; the server remains the source of truth.
export const MAX_CUSTOMER_ID_LENGTH = 64;
export const MAX_AMOUNT_CENTS = 10_000_000_000;
const CURRENCY_RE = /^[A-Z]{3}$/;
const CONTROL_CHAR_RE = /\p{Cc}/u;

export type OrderField = 'customerId' | 'amountCents' | 'currency';

export const customerIdValidator: ValidatorFn = (c) => {
  const v = typeof c.value === 'string' ? c.value : '';
  if (v.trim() === '') return { required: true };
  // The server counts runes (code points), not UTF-16 units.
  if ([...v].length > MAX_CUSTOMER_ID_LENGTH) return { tooLong: true };
  if (CONTROL_CHAR_RE.test(v)) return { controlChars: true };
  return null;
};

export const amountCentsValidator: ValidatorFn = (c) => {
  const v: unknown = c.value;
  if (v === null || v === '') return { required: true };
  if (typeof v !== 'number' || !Number.isInteger(v)) return { notInteger: true };
  if (v <= 0 || v > MAX_AMOUNT_CENTS) return { range: true };
  return null;
};

export const currencyValidator: ValidatorFn = (c) => {
  const v = typeof c.value === 'string' ? c.value : '';
  if (v === '') return { required: true };
  return CURRENCY_RE.test(v) ? null : { currencyFormat: true };
};

const MESSAGES: Record<OrderField, Record<string, string>> = {
  customerId: {
    required: 'Customer ID is required.',
    tooLong: `Customer ID must be at most ${MAX_CUSTOMER_ID_LENGTH} characters.`,
    controlChars: 'Customer ID must not contain control characters.',
  },
  amountCents: {
    required: 'Amount is required.',
    notInteger: 'Amount must be a whole number of cents.',
    range: `Amount must be greater than 0 and at most ${MAX_AMOUNT_CENTS}.`,
  },
  currency: {
    required: 'Currency is required.',
    currencyFormat: 'Currency must be exactly 3 uppercase letters, e.g. USD.',
  },
};

/** First error message of the control; the server error (key `server`) takes priority. */
export function fieldMessage(field: OrderField, errors: ValidationErrors | null): string | null {
  if (!errors) return null;
  const server: unknown = errors['server'];
  if (typeof server === 'string') return server;
  const key = Object.keys(errors).find((k) => k in MESSAGES[field]);
  return key ? MESSAGES[field][key] : null;
}

export function controlMessage(field: OrderField, control: AbstractControl): string | null {
  return control.touched || control.dirty ? fieldMessage(field, control.errors) : null;
}
