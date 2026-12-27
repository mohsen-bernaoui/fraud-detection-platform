import { Component, computed, input } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideBan, lucideCheck, lucidePause } from '@ng-icons/lucide';

import { ACTION_LABEL } from '../core/labels';
import { Action } from '../core/models';

const STYLE: Record<Action, { icon: string; classes: string }> = {
  approve: { icon: 'lucideCheck', classes: 'bg-approved-soft text-approved' },
  review: { icon: 'lucidePause', classes: 'bg-held-soft text-held' },
  decline: { icon: 'lucideBan', classes: 'bg-declined-soft text-declined' },
};

/** A decision, always as icon and word together so colour is never the only signal. */
@Component({
  selector: 'app-decision',
  imports: [NgIcon],
  providers: [provideIcons({ lucideBan, lucideCheck, lucidePause })],
  template: `
    <span class="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-xs font-semibold whitespace-nowrap" [class]="style().classes">
      <ng-icon [name]="style().icon" size="12" aria-hidden="true" />
      {{ label() }}
    </span>
  `,
})
export class Decision {
  readonly action = input.required<Action>();
  protected readonly style = computed(() => STYLE[this.action()]);
  protected readonly label = computed(() => ACTION_LABEL[this.action()]);
}
