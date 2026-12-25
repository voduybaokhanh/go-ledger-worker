import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

export type PageItem = number | 'gap';

/** First page, last page and a window around the current page; skipped ranges are replaced by 'gap'. */
export function pageItems(page: number, totalPages: number, windowSize = 1): PageItem[] {
  const keep = new Set<number>([1, totalPages]);
  for (let p = page - windowSize; p <= page + windowSize; p++) {
    if (p >= 1 && p <= totalPages) keep.add(p);
  }
  const sorted = [...keep].sort((a, b) => a - b);
  const items: PageItem[] = [];
  sorted.forEach((p, i) => {
    if (i > 0 && p - sorted[i - 1] > 1) items.push('gap');
    items.push(p);
  });
  return items;
}

@Component({
  selector: 'app-pagination',
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './pagination.html',
  styleUrl: './pagination.scss',
})
export class Pagination {
  readonly page = input.required<number>();
  readonly totalPages = input.required<number>();
  readonly totalItems = input<number>(0);
  readonly pageChange = output<number>();

  protected readonly items = computed(() => pageItems(this.page(), this.totalPages()));

  protected go(target: number): void {
    if (target >= 1 && target <= this.totalPages() && target !== this.page())
      this.pageChange.emit(target);
  }
}
