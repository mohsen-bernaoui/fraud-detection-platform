import { Component, input, output } from '@angular/core';
import { HlmButton } from '@spartan-ng/helm/button';

/** What a region shows while its data is on the way, or when it did not come. */
@Component({
  selector: 'app-load-state',
  imports: [HlmButton],
  template: `
    @if (failed()) {
      <div class="rounded-lg border bg-card p-4" role="alert">
        <p>{{ what() }} could not be loaded.</p>
        <button hlmBtn variant="outline" size="sm" type="button" class="mt-2" (click)="retry.emit()">Try again</button>
      </div>
    } @else {
      <p class="rounded-lg border bg-card p-4 text-muted-foreground" role="status">Loading {{ what().toLowerCase() }}…</p>
    }
  `,
})
export class LoadState {
  readonly what = input.required<string>();
  readonly failed = input(false);
  readonly retry = output<void>();
}
