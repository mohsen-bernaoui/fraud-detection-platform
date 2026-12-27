import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Component, inject, input, linkedSignal, output, signal } from '@angular/core';
import { FormField, form, max, min, required, validate } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { firstValueFrom } from 'rxjs';

import { Rule, WhatIf } from '../core/models';
import { WhatIfResult } from './what-if-result';

@Component({
  selector: 'app-rule-editor',
  imports: [FormField, HlmButton, HlmInput, WhatIfResult],
  template: `
    <section class="rounded-lg border bg-card p-4" [attr.aria-labelledby]="rule().id + '-title'">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 [id]="rule().id + '-title'">{{ rule().name }}</h2>
          <p class="text-sm text-muted-foreground">{{ rule().description }}</p>
        </div>
        <label class="flex items-center gap-2 py-1 text-sm">
          <input type="checkbox" class="size-4 accent-primary" [formField]="fields.enabled" />
          On<span class="sr-only">: {{ rule().name }}</span>
        </label>
      </div>
      <form class="mt-3 flex flex-wrap items-end gap-3" (submit)="preview($event)" novalidate>
        <label class="grid gap-1 text-sm font-medium">
          {{ rule().threshold_label }}
          <input hlmInput type="number" class="w-40" [formField]="fields.threshold" [attr.aria-invalid]="fields.threshold().invalid()"
                 [attr.aria-describedby]="fields.threshold().invalid() ? rule().id + '-threshold-error' : null" />
        </label>
        <label class="grid gap-1 text-sm font-medium">
          Points
          <input hlmInput type="number" class="w-24" [formField]="fields.points" [attr.aria-invalid]="fields.points().invalid()"
                 [attr.aria-describedby]="fields.points().invalid() ? rule().id + '-points-error' : null" />
        </label>
        <button hlmBtn variant="outline" type="submit" [disabled]="busy() || fields().invalid()">
          Preview effect<span class="sr-only"> of {{ rule().name }}</span>
        </button>
        @if (canSave()) {
          <button hlmBtn type="button" [disabled]="busy() || fields().invalid() || !fields().dirty()" (click)="save()">
            Save<span class="sr-only"> {{ rule().name }}</span>
          </button>
        }
      </form>
      @if (fields.threshold().invalid()) {
        <p class="mt-1 text-sm text-declined" [id]="rule().id + '-threshold-error'">Enter a whole number from 1 to 1,000,000.</p>
      }
      @if (fields.points().invalid()) {
        <p class="mt-1 text-sm text-declined" [id]="rule().id + '-points-error'">Enter a whole number from 0 to 100.</p>
      }
      <p class="mt-2 min-h-5 text-sm" role="status">{{ said() }}</p>
      @if (result(); as result) {
        <div class="overflow-x-auto" tabindex="0" role="group" [attr.aria-label]="'Preview for ' + rule().name"><app-what-if-result [result]="result" /></div>
      }
    </section>
  `,
})
export class RuleEditor {
  readonly rule = input.required<Rule>();
  readonly canSave = input(false);
  /** The rules should be read again: this one was saved, or someone else changed it. */
  readonly changed = output<void>();

  private readonly http = inject(HttpClient);
  protected readonly busy = signal(false);
  protected readonly said = signal('');

  private readonly model = linkedSignal(() => {
    const { threshold, points, enabled } = this.rule();
    return { threshold, points, enabled };
  });
  protected readonly fields = form(this.model, (path) => {
    for (const field of [path.threshold, path.points]) {
      required(field);
      validate(field, ({ value }) => (Number.isInteger(value()) ? undefined : { kind: 'whole', message: 'Not a whole number' }));
    }
    min(path.threshold, 1);
    max(path.threshold, 1_000_000);
    min(path.points, 0);
    max(path.points, 100);
  });

  /** A preview describes the values it was asked about, so editing them clears it. */
  protected readonly result = linkedSignal<unknown, WhatIf | null>({ source: this.model, computation: () => null });

  protected async preview(event: Event): Promise<void> {
    event.preventDefault();
    await this.send(async () => {
      this.result.set(await firstValueFrom(this.http.post<WhatIf>(`/api/rules/${this.rule().id}/what-if`, this.body())));
    }, 'The preview could not be run. Try again.');
  }

  protected async save(): Promise<void> {
    await this.send(async () => {
      await firstValueFrom(this.http.put(`/api/rules/${this.rule().id}`, this.body()));
      this.said.set('Saved. New payments are scored with it.');
      this.fields().reset();
      this.changed.emit();
    }, 'It was not saved. Try again.');
  }

  private body() {
    const { threshold, points, enabled } = this.model();
    return { threshold, points, enabled, version: this.rule().version };
  }

  private async send(work: () => Promise<void>, failed: string): Promise<void> {
    this.busy.set(true);
    this.said.set('');
    try {
      await work();
    } catch (error) {
      if (error instanceof HttpErrorResponse && error.status === 409) {
        this.said.set('Someone else changed this rule. Their values are loaded now.');
        this.changed.emit();
      } else {
        this.said.set(failed);
      }
    }
    this.busy.set(false);
  }
}
