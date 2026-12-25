import { ChangeDetectionStrategy, Component, input } from '@angular/core';

export type StateKind = 'loading' | 'empty' | 'error';

/** Màn loading / empty / error dùng chung. Nội dung chiếu thêm (nút hành động) đặt trong ng-content. */
@Component({
  selector: 'app-state-message',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div
      class="state"
      [class]="'state state--' + kind()"
      [attr.role]="kind() === 'error' ? 'alert' : 'status'"
    >
      <h2 class="state__title">{{ title() }}</h2>
      @if (message()) {
        <p>{{ message() }}</p>
      }
      <ng-content />
    </div>
  `,
  styleUrl: './state-message.scss',
})
export class StateMessage {
  readonly kind = input.required<StateKind>();
  readonly title = input.required<string>();
  readonly message = input<string>('');
}
