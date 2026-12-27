import { DatePipe } from '@angular/common';
import { Component, input } from '@angular/core';
import { RouterLink } from '@angular/router';
import { HlmTableImports } from '@spartan-ng/helm/table';

import { STATUS_LABEL, category, country, money, why } from '../core/labels';
import { Payment } from '../core/models';
import { Decision } from './decision';

/** The one way a payment is listed: live stream, queue and related payments all use it. */
@Component({
  selector: 'app-payment-table',
  imports: [DatePipe, RouterLink, HlmTableImports, Decision],
  template: `
    <div hlmTableContainer class="rounded-lg border bg-card" tabindex="0" role="region" [attr.aria-label]="label()">
      <table hlmTable class="min-w-[44rem]">
        <caption class="sr-only">{{ label() }}</caption>
        <thead hlmTHead>
          <tr hlmTr>
            <th hlmTh scope="col">Amount</th>
            <th hlmTh scope="col">Decision</th>
            <th hlmTh scope="col" class="text-right">Score</th>
            <th hlmTh scope="col">Card</th>
            <th hlmTh scope="col">Where</th>
            <th hlmTh scope="col">Why</th>
            <th hlmTh scope="col">Time</th>
          </tr>
        </thead>
        <tbody hlmTBody>
          @for (p of payments(); track p.id) {
            <tr hlmTr [class.arrived]="fresh().has(p.id)">
              <th hlmTh scope="row" class="font-semibold">
                <a class="link inline-block py-1" [routerLink]="['/payments', p.id]">{{ money(p.amount_cents) }}</a>
              </th>
              <td hlmTd>
                <app-decision [action]="p.action" />
                @if (p.status && p.status !== 'open') {
                  <span class="mt-1 block text-xs text-muted-foreground">{{ statusLabel[p.status] }}</span>
                }
              </td>
              <td hlmTd class="text-right">{{ p.score }}</td>
              <td hlmTd class="whitespace-nowrap">•••• {{ p.card_last4 }}</td>
              <td hlmTd>
                {{ country(p.country) }}
                <span class="block text-xs text-muted-foreground">{{ category(p.merchant_category) }}</span>
              </td>
              <td hlmTd class="max-w-72 min-w-48 whitespace-normal wrap-anywhere">{{ why(p) || 'No rule tripped' }}</td>
              <td hlmTd class="whitespace-nowrap text-muted-foreground">
                <time [attr.datetime]="p.at">{{ p.at | date: 'HH:mm:ss' }}</time>
              </td>
            </tr>
          }
        </tbody>
      </table>
    </div>
  `,
})
export class PaymentTable {
  readonly payments = input.required<Payment[]>();
  readonly label = input.required<string>();
  /** Payments to mark once as just arrived. */
  readonly fresh = input<ReadonlySet<string>>(new Set());

  protected readonly money = money;
  protected readonly country = country;
  protected readonly category = category;
  protected readonly why = why;
  protected readonly statusLabel = STATUS_LABEL;
}
