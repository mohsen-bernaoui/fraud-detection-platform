import { httpResource } from '@angular/common/http';
import { Component, inject } from '@angular/core';

import { Auth } from '../core/auth';
import { Rule } from '../core/models';
import { LoadState } from '../ui/load-state';
import { RuleEditor } from '../ui/rule-editor';

@Component({
  imports: [LoadState, RuleEditor],
  template: `
    <h1>Rules</h1>
    <p class="mt-1 max-w-2xl text-muted-foreground">
      A payment's score is the sum of the points of the rules it trips. 40 or more holds it for review, 80 or more declines it.
      Preview a change to see what it would have done before you save it.
    </p>
    @if (!auth.isAdmin()) {
      <p class="mt-3 rounded-lg border bg-card p-3 text-sm">You can preview changes. Saving them needs an admin account.</p>
    }
    <div class="mt-4 grid grid-cols-1 gap-4">
      @if (!rules.hasValue()) {
        <app-load-state what="The rules" [failed]="!!rules.error()" (retry)="rules.reload()" />
      } @else {
        @for (rule of rules.value(); track rule.id) {
          <app-rule-editor [rule]="rule" [canSave]="auth.isAdmin()" (changed)="rules.reload()" />
        }
      }
    </div>
  `,
})
export class RulesPage {
  protected readonly auth = inject(Auth);
  protected readonly rules = httpResource<Rule[]>(() => '/api/rules');
}
