import { httpResource } from '@angular/common/http';
import { Component, computed, inject, input, linkedSignal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';

import { OverviewStore } from '../core/overview';
import { CaseStatus, Queue } from '../core/models';
import { LoadState } from '../ui/load-state';
import { PaymentTable } from '../ui/payment-table';

const TABS: { status: CaseStatus; name: string; empty: string }[] = [
  { status: 'open', name: 'Open', empty: 'Nothing is waiting for review. Launch an attack on the Live page to create a case.' },
  { status: 'fraud', name: 'Confirmed fraud', empty: 'No case has been confirmed as fraud yet.' },
  { status: 'legitimate', name: 'Cleared', empty: 'No case has been cleared yet.' },
];

@Component({
  imports: [RouterLink, HlmButton, LoadState, PaymentTable],
  template: `
    <h1>Review queue</h1>
    <p class="mt-1 text-muted-foreground">Payments the engine held or declined. Open ones are listed riskiest first.</p>
    <nav class="mt-4 flex flex-wrap gap-1" aria-label="Case status">
      @for (t of tabs; track t.status) {
        <a hlmBtn size="sm" [variant]="t.status === tab().status ? 'default' : 'outline'" routerLink="/queue"
           [queryParams]="{ status: t.status }" [attr.aria-current]="t.status === tab().status ? 'page' : null">{{ t.name }}</a>
      }
    </nav>

    <div class="mt-3 grid grid-cols-1 gap-2">
      @if (!list.hasValue()) {
        <app-load-state what="The queue" [failed]="!!list.error()" (retry)="list.reload()" />
      } @else {
        <div class="flex min-h-8 flex-wrap items-center gap-3 text-sm">
          <p>{{ list.value().total }} {{ list.value().total === 1 ? 'case' : 'cases' }}@if (list.value().total > list.value().items.length) {, showing the first {{ list.value().items.length }}}</p>
          <!-- The list is never reshuffled under the reader; new cases wait behind this button. -->
          @if (waiting() > 0) {
            <button hlmBtn size="sm" variant="outline" type="button" (click)="refresh()">{{ waiting() }} new, show them</button>
          }
        </div>
        @if (list.value().items.length) {
          <app-payment-table [label]="tab().name + ' cases'" [payments]="list.value().items" />
        } @else {
          <p class="rounded-lg border bg-card p-4">{{ tab().empty }}</p>
        }
      }
    </div>
  `,
})
export class QueuePage {
  /** From ?status= in the address, so a tab can be linked and survives a reload. */
  readonly status = input<string>();

  private readonly overview = inject(OverviewStore);
  protected readonly tabs = TABS;
  protected readonly tab = computed(() => TABS.find((t) => t.status === this.status()) ?? TABS[0]);
  protected readonly list = httpResource<Queue>(() => `/api/cases?status=${this.tab().status}&limit=100`);

  /** The open count when this list was loaded. */
  private readonly baseline = linkedSignal<{ loaded: boolean; open: number | null }, number | null>({
    source: () => ({ loaded: this.list.hasValue(), open: this.overview.open() }),
    computation: (now, previous) => (now.loaded && previous?.value != null ? previous.value : now.open),
  });
  protected readonly waiting = computed(() => {
    const open = this.overview.open();
    const before = this.baseline();
    return this.tab().status === 'open' && open !== null && before !== null ? Math.max(0, open - before) : 0;
  });

  protected refresh(): void {
    this.baseline.set(this.overview.open());
    this.list.reload();
  }
}
