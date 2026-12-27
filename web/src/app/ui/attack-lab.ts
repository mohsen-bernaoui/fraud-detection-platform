import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Component, inject, signal } from '@angular/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { firstValueFrom } from 'rxjs';

const SCENARIOS = [
  { id: 'card_testing', name: 'Card testing', what: 'A bot tries six stolen cards from one device for tiny amounts.' },
  { id: 'stolen_abroad', name: 'Stolen card abroad', what: 'A card used at home turns up in another country on a new device.' },
  { id: 'spending_spree', name: 'Spending spree', what: 'One card is emptied into gift cards, eight payments in a row.' },
];

/** Buttons that make the simulator misbehave, so the engine can be watched reacting. */
@Component({
  selector: 'app-attack-lab',
  imports: [HlmButton],
  template: `
    <section class="rounded-lg border bg-card p-4" aria-labelledby="lab-title">
      <h2 id="lab-title">Attack the system</h2>
      <p class="mt-1 text-sm text-muted-foreground">Launch a simulated attack and watch the payments arrive below, with the reason for each decision.</p>
      <ul class="mt-3 grid gap-3 md:grid-cols-3">
        @for (scenario of scenarios; track scenario.id) {
          <li class="flex flex-col items-start gap-2 rounded-md border p-3">
            <p class="text-sm"><span class="block font-semibold">{{ scenario.name }}</span>{{ scenario.what }}</p>
            <button hlmBtn size="sm" type="button" class="mt-auto" [disabled]="busy()" (click)="launch(scenario)">
              Launch<span class="sr-only"> {{ scenario.name.toLowerCase() }} attack</span>
            </button>
          </li>
        }
      </ul>
      <p class="mt-2 min-h-5 text-sm" role="status">{{ said() }}</p>
    </section>
  `,
})
export class AttackLab {
  private readonly http = inject(HttpClient);
  protected readonly scenarios = SCENARIOS;
  protected readonly busy = signal(false);
  protected readonly said = signal('');

  protected async launch(scenario: (typeof SCENARIOS)[number]): Promise<void> {
    this.busy.set(true);
    this.said.set('');
    try {
      await firstValueFrom(this.http.post(`/api/demo/${scenario.id}`, null));
      this.said.set(`${scenario.name} attack started.`);
    } catch (error) {
      const running = error instanceof HttpErrorResponse && error.status === 409;
      this.said.set(running ? 'An attack is still running. Try again in a few seconds.' : 'The attack could not be started. Try again.');
    }
    this.busy.set(false);
  }
}
