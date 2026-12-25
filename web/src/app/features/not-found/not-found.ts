import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink } from '@angular/router';
import { StateMessage } from '../../shared/state-message/state-message';

@Component({
  selector: 'app-not-found',
  imports: [StateMessage, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <h1>Page not found</h1>
    <app-state-message
      kind="error"
      title="This page does not exist"
      message="Check the address or go back to the order list."
    >
      <a class="btn btn--primary" routerLink="/orders">Back to orders</a>
    </app-state-message>
  `,
})
export class NotFound {}
