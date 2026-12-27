import { DatePipe } from '@angular/common';
import { Component, computed, input, signal } from '@angular/core';

import { Minute } from '../core/models';

const HEIGHT = 96;
const SLOT = 20;
const BAR = 14;

/** A round number above the tallest bar, so the gridlines are whole payments. */
export function niceMax(value: number): number {
  const steps = [4, 8, 12, 20, 40, 60, 100, 200, 400, 1000];
  return steps.find((step) => step >= value) ?? Math.ceil(value / 500) * 500;
}

/** Held and declined payments per minute. Approved ones are left out: they would dwarf both. */
@Component({
  selector: 'app-flag-chart',
  imports: [DatePipe],
  template: `
    <figure class="rounded-lg border bg-card p-4">
      <figcaption class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h2>Flagged payments per minute</h2>
        <p class="flex gap-3 text-xs text-muted-foreground">
          <span><span class="mr-1 inline-block size-2.5 rounded-sm bg-held-fill" aria-hidden="true"></span>Held</span>
          <span><span class="mr-1 inline-block size-2.5 rounded-sm bg-declined-fill" aria-hidden="true"></span>Declined</span>
        </p>
      </figcaption>
      <p class="mt-1 min-h-5 text-sm text-muted-foreground">
        @if (pointed(); as minute) {
          {{ minute.at | date: 'HH:mm' }}: {{ minute.held }} held, {{ minute.declined }} declined, {{ minute.approved }} approved
        } @else {
          Last 30 minutes. {{ totals().held }} held, {{ totals().declined }} declined.
        }
      </p>
      <div class="mt-2 flex gap-2">
        <div class="flex h-24 flex-col justify-between text-right text-[11px] leading-none text-muted-foreground" aria-hidden="true">
          <span>{{ max() }}</span>
          <span>{{ max() / 2 }}</span>
          <span>0</span>
        </div>
        <svg class="h-24 w-full" [attr.viewBox]="'0 0 ' + width + ' ' + height" preserveAspectRatio="none" role="img"
             [attr.aria-label]="'Flagged payments per minute. ' + totals().held + ' held and ' + totals().declined + ' declined in 30 minutes. The table below has each minute.'"
             (pointerleave)="pointed.set(null)">
          @for (line of [0, height / 2, height]; track line) {
            <line x1="0" [attr.x2]="width" [attr.y1]="line" [attr.y2]="line" class="stroke-border" vector-effect="non-scaling-stroke" />
          }
          @for (bar of bars(); track bar.minute.at) {
            <g (pointerenter)="pointed.set(bar.minute)">
              <rect [attr.x]="bar.x - 3" y="0" [attr.width]="slot" [attr.height]="height" fill="transparent" />
              <rect class="bar-held fill-held-fill" [attr.x]="bar.x" [attr.y]="bar.heldY" [attr.width]="barWidth" [attr.height]="bar.held" />
              <rect class="bar-declined fill-declined-fill" [attr.x]="bar.x" [attr.y]="bar.declinedY" [attr.width]="barWidth" [attr.height]="bar.declined" />
            </g>
          }
        </svg>
      </div>
      <div class="mt-1 flex justify-between pl-7 text-[11px] text-muted-foreground" aria-hidden="true">
        <span>{{ minutes()[0]?.at | date: 'HH:mm' }}</span>
        <span>now</span>
      </div>
      <details class="mt-2 text-sm">
        <summary class="w-fit cursor-pointer py-1 text-muted-foreground">Show as a table</summary>
        <table class="mt-1 w-full max-w-sm">
          <thead>
            <tr class="text-left">
              <th scope="col">Minute</th>
              <th scope="col" class="text-right">Held</th>
              <th scope="col" class="text-right">Declined</th>
            </tr>
          </thead>
          <tbody>
            @for (minute of flagged(); track minute.at) {
              <tr>
                <th scope="row" class="text-left font-normal">{{ minute.at | date: 'HH:mm' }}</th>
                <td class="text-right">{{ minute.held }}</td>
                <td class="text-right">{{ minute.declined }}</td>
              </tr>
            } @empty {
              <tr><td colspan="3">Nothing was flagged.</td></tr>
            }
          </tbody>
        </table>
      </details>
    </figure>
  `,
})
export class FlagChart {
  readonly minutes = input.required<Minute[]>();

  protected readonly pointed = signal<Minute | null>(null);
  protected readonly height = HEIGHT;
  protected readonly slot = SLOT;
  protected readonly barWidth = BAR;
  protected readonly width = 30 * SLOT;

  protected readonly max = computed(() => niceMax(Math.max(0, ...this.minutes().map((m) => m.held + m.declined))));
  protected readonly flagged = computed(() => this.minutes().filter((m) => m.held || m.declined));
  protected readonly totals = computed(() => ({
    held: this.minutes().reduce((sum, m) => sum + m.held, 0),
    declined: this.minutes().reduce((sum, m) => sum + m.declined, 0),
  }));

  protected readonly bars = computed(() => {
    const scale = HEIGHT / this.max();
    return this.minutes().map((minute, i) => {
      const held = minute.held * scale;
      const declined = minute.declined * scale;
      // Two pixels of background keep the two segments apart.
      const gap = held && declined ? 2 : 0;
      return {
        minute,
        x: i * SLOT + (SLOT - BAR) / 2,
        held,
        heldY: HEIGHT - held,
        declined: Math.max(0, declined - gap),
        declinedY: HEIGHT - held - declined,
      };
    });
  });
}
