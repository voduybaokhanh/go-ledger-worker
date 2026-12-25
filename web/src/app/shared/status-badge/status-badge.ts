import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { OrderStatus } from '../../core/order.models';

@Component({
  selector: 'app-status-badge',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<span [class]="'badge badge--' + status().toLowerCase()">{{ status() }}</span>`,
  styleUrl: './status-badge.scss',
})
export class StatusBadge {
  readonly status = input.required<OrderStatus>();
}
