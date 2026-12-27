import { DatePipe } from '@angular/common';
import { HttpClient, HttpErrorResponse, httpResource } from '@angular/common/http';
import { Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';
import { firstValueFrom } from 'rxjs';

import { STATUS_LABEL, category, country, money } from '../core/labels';
import { OverviewStore } from '../core/overview';
import { Payment, Queue, Verdict } from '../core/models';
import { Decision } from '../ui/decision';
import { LoadState } from '../ui/load-state';
import { PaymentTable } from '../ui/payment-table';

interface Detail {
  payment: Payment;
  related: Payment[];
}

@Component({
  imports: [DatePipe, RouterLink, HlmButton, Decision, LoadState, PaymentTable],
  template: `
    <p class="text-sm"><a class="link py-1" routerLink="/queue">Back to the queue</a></p>
    @if (missing()) {
      <h1 class="mt-3">This payment does not exist</h1>
      <p class="mt-1">It may belong to an earlier run of the demo.</p>
    } @else if (!detail.hasValue()) {
      <div class="mt-3"><app-load-state what="The payment" [failed]="!!detail.error()" (retry)="detail.reload()" /></div>
    } @else {
      @let p = detail.value().payment;
      <h1 class="mt-3">{{ money(p.amount_cents) }} on card ending {{ p.card_last4 }}</h1>
      <p class="mt-2 flex flex-wrap items-center gap-2 text-sm">
        <app-decision [action]="p.action" />
        <span>Risk score {{ p.score }} of 100</span>
        @if (p.status) {
          <span class="text-muted-foreground">· {{ statusLabel[p.status] }}@if (p.resolved_by) { by {{ p.resolved_by }} at {{ p.resolved_at | date: 'HH:mm' }}}</span>
        }
      </p>

      <div class="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <section class="rounded-lg border bg-card p-4" aria-labelledby="why-title">
          <h2 id="why-title">{{ p.action === 'approve' ? 'Why it was approved' : 'Why it was flagged' }}</h2>
          <ul class="mt-2 grid gap-2">
            @for (reason of p.reasons; track reason.rule) {
              <li class="flex justify-between gap-4 border-t pt-2">
                <span class="wrap-anywhere">{{ reason.detail }}</span>
                @if (reason.points) {
                  <span class="whitespace-nowrap text-muted-foreground">+{{ reason.points }}</span>
                }
              </li>
            } @empty {
              <li>No rule was tripped.</li>
            }
          </ul>
          @if (p.model_risk !== undefined) {
            <h3 class="mt-4 text-sm font-semibold">Second opinion</h3>
            <p class="mt-1 text-sm">A trained model puts the chance of fraud at {{ p.model_risk >= 100 ? 'over 99' : p.model_risk < 1 ? 'under 1' : p.model_risk }} in 100.</p>
            <p class="mt-1 text-sm text-muted-foreground">It learnt from simulated payments. The rules above made the decision; this did not.</p>
          }
        </section>
        <dl class="grid content-start gap-x-4 gap-y-1 rounded-lg border bg-card p-4 text-sm [grid-template-columns:auto_1fr] wrap-anywhere">
          <dt class="text-muted-foreground">Time</dt><dd>{{ p.at | date: 'd MMM, HH:mm:ss' }}</dd>
          <dt class="text-muted-foreground">Merchant</dt><dd>{{ p.merchant_id }}</dd>
          <dt class="text-muted-foreground">Category</dt><dd>{{ category(p.merchant_category) }}</dd>
          <dt class="text-muted-foreground">Country</dt><dd>{{ country(p.country) }}</dd>
          <dt class="text-muted-foreground">Card token</dt><dd>{{ p.card_token }}</dd>
          <dt class="text-muted-foreground">Device</dt><dd>{{ p.device_id }}</dd>
        </dl>
      </div>

      @if (p.status === 'open') {
        <section class="mt-4 rounded-lg border bg-card p-4" aria-labelledby="verdict-title">
          <h2 id="verdict-title">Your verdict</h2>
          <p class="mt-1 text-sm text-muted-foreground">Confirming fraud blocks this card and this device from then on. It cannot be undone here.</p>
          <div class="mt-3 flex flex-wrap gap-2">
            <button hlmBtn variant="destructive" type="button" [disabled]="busy()" (click)="resolve('fraud')">Confirm fraud</button>
            <button hlmBtn variant="outline" type="button" [disabled]="busy()" (click)="resolve('legitimate')">Mark legitimate</button>
          </div>
        </section>
      }
      <p class="mt-3 min-h-5 text-sm" role="status">{{ said() }}</p>
      @if (p.status && p.status !== 'open') {
        <button hlmBtn type="button" (click)="next()">Next open case</button>
      }

      <section class="mt-6 min-w-0" aria-labelledby="related-title">
        <h2 id="related-title" class="mb-2">Same card or device, recently</h2>
        @if (detail.value().related.length) {
          <app-payment-table label="Related payments" [payments]="detail.value().related" />
        } @else {
          <p class="rounded-lg border bg-card p-4">Nothing else from this card or device.</p>
        }
      </section>
    }
  `,
})
export class PaymentPage {
  readonly id = input.required<string>();

  private readonly http = inject(HttpClient);
  private readonly router = inject(Router);
  private readonly overview = inject(OverviewStore);
  protected readonly detail = httpResource<Detail>(() => `/api/cases/${encodeURIComponent(this.id())}`);
  protected readonly missing = computed(() => (this.detail.error() as HttpErrorResponse | undefined)?.status === 404);
  protected readonly busy = signal(false);
  protected readonly said = signal('');

  protected readonly money = money;
  protected readonly country = country;
  protected readonly category = category;
  protected readonly statusLabel = STATUS_LABEL;

  constructor() {
    // Moving to another payment keeps this component, so its messages must not follow.
    effect(() => {
      this.id();
      untracked(() => this.said.set(''));
    });
  }

  protected async resolve(verdict: Verdict): Promise<void> {
    const payment = this.detail.value()!.payment;
    this.busy.set(true);
    this.said.set('');
    try {
      await firstValueFrom(this.http.post(`/api/cases/${payment.id}/resolve`, { verdict, version: payment.version }));
      this.said.set(verdict === 'fraud' ? 'Recorded as fraud. The card and device are now blocked.' : 'Recorded as legitimate.');
    } catch (error) {
      const taken = error instanceof HttpErrorResponse && error.status === 409;
      this.said.set(taken ? 'Someone else resolved this case first. Their verdict is shown above.' : 'Your verdict was not saved. Try again.');
    }
    this.detail.reload();
    this.overview.data.reload();
    this.busy.set(false);
  }

  protected async next(): Promise<void> {
    const queue = await firstValueFrom(this.http.get<Queue>('/api/cases?status=open&limit=1'));
    await this.router.navigate(queue.items.length ? ['/payments', queue.items[0].id] : ['/queue']);
  }
}
