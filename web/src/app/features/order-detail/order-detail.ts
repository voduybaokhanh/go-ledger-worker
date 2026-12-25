import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from '@angular/core';
import { toObservable, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { catchError, concat, map, of, switchMap } from 'rxjs';
import { ApiProblem, toApiProblem } from '../../core/api-problem';
import { Order } from '../../core/order.models';
import { OrdersApi } from '../../core/orders-api.service';
import { MoneyPipe } from '../../shared/money.pipe';
import { StateMessage } from '../../shared/state-message/state-message';
import { StatusBadge } from '../../shared/status-badge/status-badge';

type DetailState =
  { kind: 'loading' } | { kind: 'error'; problem: ApiProblem } | { kind: 'ready'; order: Order };

@Component({
  selector: 'app-order-detail',
  imports: [DatePipe, RouterLink, MoneyPipe, StateMessage, StatusBadge],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './order-detail.html',
  styleUrl: './order-detail.scss',
})
export class OrderDetail {
  private readonly api = inject(OrdersApi);
  private readonly reloadTick = signal(0);

  /** Bound from the route param via withComponentInputBinding. */
  readonly id = input.required<string>();

  protected readonly state = signal<DetailState>({ kind: 'loading' });
  protected readonly order = computed(() => {
    const s = this.state();
    return s.kind === 'ready' ? s.order : null;
  });
  protected readonly problem = computed(() => {
    const s = this.state();
    return s.kind === 'error' ? s.problem : null;
  });

  constructor() {
    toObservable(computed(() => ({ id: this.id(), tick: this.reloadTick() })))
      .pipe(
        switchMap(({ id }) =>
          concat(
            of<DetailState>({ kind: 'loading' }),
            this.api.get(id).pipe(
              map((order): DetailState => ({ kind: 'ready', order })),
              catchError((err: unknown) =>
                of<DetailState>({ kind: 'error', problem: toApiProblem(err) }),
              ),
            ),
          ),
        ),
        takeUntilDestroyed(),
      )
      .subscribe((s) => this.state.set(s));
  }

  protected reload(): void {
    this.reloadTick.update((n) => n + 1);
  }
}
