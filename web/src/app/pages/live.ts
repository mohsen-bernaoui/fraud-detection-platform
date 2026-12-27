import { httpResource } from '@angular/common/http';
import { Component, DestroyRef, computed, inject, linkedSignal, signal } from '@angular/core';
import { RouterLink } from '@angular/router';

import { money } from '../core/labels';
import { LiveFeed } from '../core/live';
import { Payment } from '../core/models';
import { OverviewStore } from '../core/overview';
import { AttackLab } from '../ui/attack-lab';
import { FlagChart } from '../ui/flag-chart';
import { LoadState } from '../ui/load-state';
import { PaymentTable } from '../ui/payment-table';

const SHOWN = 25;
const RECONCILE_MS = 10_000;

/** What was loaded and what has streamed in since, newest first, each payment once. */
export function merge(loaded: Payment[], streamed: Payment[], flaggedOnly: boolean): Payment[] {
  const byId = new Map([...loaded, ...streamed].map((p) => [p.id, p]));
  return [...byId.values()]
    .filter((p) => !flaggedOnly || p.action !== 'approve')
    .sort((a, b) => b.at.localeCompare(a.at))
    .slice(0, SHOWN);
}

@Component({
  imports: [RouterLink, AttackLab, FlagChart, LoadState, PaymentTable],
  template: `
    <h1>Live payments</h1>
    @if (feed.lost()) {
      <p class="mt-3 rounded-lg border bg-held-soft p-3 text-sm text-held" role="alert">The live stream was lost. Reconnecting…</p>
    }
    <div class="mt-4 grid grid-cols-1 gap-4">
      <app-attack-lab />

      @if (overview.data.hasValue()) {
        <div class="grid gap-4 lg:grid-cols-[14rem_1fr]">
          <dl class="grid grid-cols-2 gap-3 lg:grid-cols-1">
            <div class="rounded-lg border bg-card p-4">
              <dt class="text-sm text-muted-foreground">Waiting for review</dt>
              <dd class="text-2xl font-semibold">
                <a class="link" routerLink="/queue">{{ overview.data.value().open }}<span class="sr-only"> open cases</span></a>
              </dd>
            </div>
            <div class="rounded-lg border bg-card p-4">
              <dt class="text-sm text-muted-foreground">Confirmed as fraud</dt>
              <dd class="text-2xl font-semibold">{{ overview.data.value().confirmed_fraud }}</dd>
            </div>
          </dl>
          <app-flag-chart [minutes]="overview.data.value().minutes" />
        </div>
      } @else {
        <app-load-state what="The counts" [failed]="!!overview.data.error()" (retry)="overview.data.reload()" />
      }

      <section>
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <h2>Latest payments</h2>
          <label class="flex items-center gap-2 py-1 text-sm">
            <input type="checkbox" class="size-4 accent-primary" [checked]="flaggedOnly()" (change)="flaggedOnly.set($any($event.target).checked)" />
            Held and declined only
          </label>
        </div>
        @if (shown().length) {
          <app-payment-table label="Latest payments" [payments]="shown()" [fresh]="fresh()" />
        } @else if (!recent.hasValue()) {
          <app-load-state what="The payments" [failed]="!!recent.error()" (retry)="recent.reload()" />
        } @else if (flaggedOnly()) {
          <p class="rounded-lg border bg-card p-4">Nothing has been held or declined lately. Launch an attack above.</p>
        } @else {
          <p class="rounded-lg border bg-card p-4">No payments yet. The simulator sends about one a second.</p>
        }
      </section>
      <p class="sr-only" aria-live="polite">{{ announcement() }}</p>
    </div>
  `,
})
export class LivePage {
  protected readonly feed = inject(LiveFeed);
  protected readonly overview = inject(OverviewStore);
  protected readonly recent = httpResource<Payment[]>(() => '/api/activity?limit=200');

  protected readonly flaggedOnly = signal(false);
  /** The last list that loaded, kept while a later refresh is failing. */
  private readonly loaded = linkedSignal<Payment[] | undefined, Payment[]>({
    source: () => (this.recent.hasValue() ? this.recent.value() : undefined),
    computation: (next, previous) => next ?? previous?.value ?? [],
  });
  protected readonly shown = computed(() => merge(this.loaded(), this.feed.arrived(), this.flaggedOnly()));
  /** Only held and declined arrivals are marked: flashing a row every second would be noise. */
  protected readonly fresh = computed(() => new Set(this.feed.arrived().filter((p) => p.action !== 'approve').map((p) => p.id)));
  /** Only declines are read out; announcing every payment would be noise. */
  protected readonly announcement = computed(() => {
    const declined = this.feed.arrived().find((p) => p.action === 'decline');
    return declined ? `Declined: ${money(declined.amount_cents)} on card ending ${declined.card_last4}` : '';
  });

  constructor() {
    // The stream is for speed and can miss things, for example while the server restarts. The
    // list is checked against the server now and then, so nothing stays missing.
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') this.recent.reload();
    }, RECONCILE_MS);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }
}
