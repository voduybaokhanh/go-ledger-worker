import { Pipe, PipeTransform } from '@angular/core';

/** Formats integer cents using BigInt, never going through float. Assumes 2 decimal places. */
export function formatMoney(cents: number, currency: string): string {
  if (!Number.isSafeInteger(cents))
    throw new RangeError(`amountCents must be a safe integer, got ${cents}`);
  const abs = BigInt(Math.abs(cents));
  const major = (abs / 100n).toLocaleString('en-US');
  const minor = (abs % 100n).toString().padStart(2, '0');
  return `${cents < 0 ? '-' : ''}${major}.${minor} ${currency}`;
}

@Pipe({ name: 'money' })
export class MoneyPipe implements PipeTransform {
  transform(cents: number, currency: string): string {
    return formatMoney(cents, currency);
  }
}
