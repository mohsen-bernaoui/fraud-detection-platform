import { Component, computed, input } from '@angular/core';

import { Outcome, WhatIf } from '../core/models';

const ROWS: { key: keyof Outcome; name: string }[] = [
  { key: 'frauds_caught', name: 'Known frauds caught' },
  { key: 'honest_flagged', name: 'Known honest ones flagged' },
  { key: 'held', name: 'All payments held' },
  { key: 'declined', name: 'All payments declined' },
];

export function change(before: number, after: number): string {
  if (before === after) return 'No change';
  return `${Math.abs(after - before)} ${after > before ? 'more' : 'fewer'}`;
}

@Component({
  selector: 'app-what-if-result',
  template: `
    <table class="mt-1 w-full max-w-lg text-sm">
      <caption class="mb-1 text-left text-muted-foreground">
        Replayed {{ result().sample }} past payments, {{ result().frauds_total }} of them known to be fraud. Nothing was saved.
      </caption>
      <thead>
        <tr class="border-b text-left">
          <th scope="col" class="py-1">Outcome</th>
          <th scope="col" class="py-1 text-right">Now</th>
          <th scope="col" class="py-1 text-right">With this change</th>
          <th scope="col" class="py-1 pl-4">Difference</th>
        </tr>
      </thead>
      <tbody>
        @for (row of rows(); track row.name) {
          <tr class="border-b">
            <th scope="row" class="py-1 text-left font-normal">{{ row.name }}</th>
            <td class="py-1 text-right">{{ row.now }}</td>
            <td class="py-1 text-right font-semibold">{{ row.then }}</td>
            <td class="py-1 pl-4">{{ row.change }}</td>
          </tr>
        }
      </tbody>
    </table>
  `,
})
export class WhatIfResult {
  readonly result = input.required<WhatIf>();
  protected readonly rows = computed(() => {
    const { current, proposed } = this.result();
    return ROWS.map(({ key, name }) => ({ name, now: current[key], then: proposed[key], change: change(current[key], proposed[key]) }));
  });
}
