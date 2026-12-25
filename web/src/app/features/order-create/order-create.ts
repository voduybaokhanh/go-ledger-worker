import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormControl, FormGroup, ReactiveFormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ApiProblem, toApiProblem } from '../../core/api-problem';
import { IdempotencyKeyService } from '../../core/idempotency-key.service';
import { CreateOrderRequest, CreateOrderResult } from '../../core/order.models';
import {
  OrderField,
  amountCentsValidator,
  controlMessage,
  currencyValidator,
  customerIdValidator,
} from '../../core/order-form';
import { OrdersApi } from '../../core/orders-api.service';
import { MoneyPipe } from '../../shared/money.pipe';
import { StatusBadge } from '../../shared/status-badge/status-badge';

@Component({
  selector: 'app-order-create',
  imports: [ReactiveFormsModule, RouterLink, MoneyPipe, StatusBadge],
  // Own key for each opening of the form.
  providers: [IdempotencyKeyService],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './order-create.html',
  styleUrl: './order-create.scss',
})
export class OrderCreate {
  private readonly api = inject(OrdersApi);
  protected readonly keys = inject(IdempotencyKeyService);

  protected readonly form = new FormGroup({
    customerId: new FormControl('', { nonNullable: true, validators: [customerIdValidator] }),
    amountCents: new FormControl<number | null>(null, { validators: [amountCentsValidator] }),
    currency: new FormControl('USD', { nonNullable: true, validators: [currencyValidator] }),
  });

  protected readonly submitting = signal(false);
  protected readonly problem = signal<ApiProblem | null>(null);
  protected readonly result = signal<CreateOrderResult | null>(null);
  // Shows the current key; updated after each rotate.
  protected readonly displayedKey = signal(this.keys.current);

  protected message(field: OrderField): string | null {
    return controlMessage(field, this.form.controls[field]);
  }

  protected submit(): void {
    if (this.submitting()) return;
    if (this.form.invalid) {
      this.form.markAllAsTouched();
      return;
    }
    const payload = this.payload();
    const key = this.keys.keyFor(payload);
    this.displayedKey.set(key);
    this.submitting.set(true);
    this.problem.set(null);

    this.api.create(key, payload).subscribe({
      next: (res) => {
        this.keys.rotate();
        this.displayedKey.set(this.keys.current);
        this.result.set(res);
        this.submitting.set(false);
      },
      error: (err: unknown) => {
        const p = toApiProblem(err);
        // The key is already bound to different content: resending with the old key would keep failing, so rotate the key.
        if (p.code === 'IDEMPOTENCY_KEY_REUSED') {
          this.keys.rotate();
          this.displayedKey.set(this.keys.current);
        }
        this.applyServerFieldErrors(p);
        this.problem.set(p);
        this.submitting.set(false);
      },
    });
  }

  protected createAnother(): void {
    this.result.set(null);
    this.problem.set(null);
    this.form.reset({ customerId: '', amountCents: null, currency: 'USD' });
  }

  private payload(): CreateOrderRequest {
    const v = this.form.getRawValue();
    return {
      customerId: v.customerId.trim(),
      amountCents: v.amountCents as number,
      currency: v.currency,
    };
  }

  private applyServerFieldErrors(p: ApiProblem): void {
    for (const [field, msg] of Object.entries(p.fieldErrors)) {
      const control = this.form.get(field);
      if (!control) continue;
      control.setErrors({ ...control.errors, server: msg });
      control.markAsTouched();
    }
  }
}
