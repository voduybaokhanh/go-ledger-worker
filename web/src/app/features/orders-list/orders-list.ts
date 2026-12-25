import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable, toSignal } from '@angular/core/rxjs-interop';
import { DatePipe } from '@angular/common';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { Observable, catchError, concat, map, of, switchMap, timer } from 'rxjs';
import { toApiProblem } from '../../core/api-problem';
import { ListQuery, ORDER_STATUSES, OrderPage } from '../../core/order.models';
import { OrdersApi } from '../../core/orders-api.service';
import { MoneyPipe } from '../../shared/money.pipe';
import { Pagination } from '../../shared/pagination/pagination';
import { StateMessage } from '../../shared/state-message/state-message';
import { StatusBadge } from '../../shared/status-badge/status-badge';

const DEFAULT_PAGE_SIZE = 10;
/** Refresh interval while PENDING orders remain. */
export const POLL_MS = 5_000;

type ListState =
  { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; page: OrderPage };

/** Filter + page live in the URL: shareable, survives refresh, and the back button works. */
export function parseListQuery(params: { get(name: string): string | null }): ListQuery {
  const page = Number(params.get('page'));
  const status = params.get('status');
  return {
    page: Number.isInteger(page) && page >= 1 ? page : 1,
    pageSize: DEFAULT_PAGE_SIZE,
    status: ORDER_STATUSES.find((s) => s === status) ?? null,
  };
}

@Component({
  selector: 'app-orders-list',
  imports: [DatePipe, RouterLink, MoneyPipe, Pagination, StateMessage, StatusBadge],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './orders-list.html',
  styleUrl: './orders-list.scss',
})
export class OrdersList {
  private readonly api = inject(OrdersApi);
  private readonly router = inject(Router);

  protected readonly statuses = ORDER_STATUSES;
  private readonly reloadTick = signal(0);
  protected readonly query = toSignal(
    inject(ActivatedRoute).queryParamMap.pipe(map(parseListQuery)),
    { requireSync: true },
  );
  protected readonly state = signal<ListState>({ kind: 'loading' });
  protected readonly readyPage = computed(() => {
    const s = this.state();
    return s.kind === 'ready' ? s.page : null;
  });
  protected readonly errorMessage = computed(() => {
    const s = this.state();
    return s.kind === 'error' ? s.message : '';
  });
  protected readonly polling = computed(
    () => this.readyPage()?.data.some((o) => o.status === 'PENDING') ?? false,
  );

  constructor() {
    toObservable(computed(() => ({ q: this.query(), tick: this.reloadTick() })))
      .pipe(
        // switchMap cancels the old request and polling loop when the filter/page changes; takeUntilDestroyed cancels on leaving the page.
        switchMap(({ q }) => this.load$(q, false)),
        takeUntilDestroyed(),
      )
      .subscribe((s) => this.state.set(s));
  }

  protected setStatus(value: string): void {
    this.navigate({ status: value || null, page: null });
  }

  protected setPage(page: number): void {
    this.navigate({ page });
  }

  protected reload(): void {
    this.reloadTick.update((n) => n + 1);
  }

  private navigate(queryParams: Record<string, string | number | null>): void {
    void this.router.navigate([], { queryParams, queryParamsHandling: 'merge' });
  }

  // Show loading the first time; polling runs silently (keeping the old table) to avoid flicker.
  private load$(q: ListQuery, silent: boolean): Observable<ListState> {
    const fetch$ = this.api.list(q).pipe(
      map((page): ListState => ({ kind: 'ready', page })),
      catchError((err: unknown) =>
        of<ListState>({ kind: 'error', message: toApiProblem(err).message }),
      ),
    );
    const first$ = silent ? fetch$ : concat(of<ListState>({ kind: 'loading' }), fetch$);
    return first$.pipe(
      switchMap((s) =>
        s.kind === 'ready' && s.page.data.some((o) => o.status === 'PENDING')
          ? concat(of(s), timer(POLL_MS).pipe(switchMap(() => this.load$(q, true))))
          : of(s),
      ),
    );
  }
}
