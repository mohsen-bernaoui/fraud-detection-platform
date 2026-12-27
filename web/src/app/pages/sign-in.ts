import { HttpErrorResponse } from '@angular/common/http';
import { Component, inject, signal } from '@angular/core';
import { FormField, form, required, submit } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';

import { Auth } from '../core/auth';

function problemFrom(error: unknown): string {
  const status = error instanceof HttpErrorResponse ? error.status : 0;
  if (status === 401) return 'Wrong username or password.';
  if (status === 429) return 'Too many tries. Wait a few seconds and try again.';
  return 'Sign-in is not answering. Try again in a moment.';
}

@Component({
  imports: [FormField, HlmButton, HlmInput],
  template: `
    <div class="mx-auto mt-8 max-w-sm sm:mt-16">
      <h1>Fraud Desk</h1>
      <p class="mt-1 text-muted-foreground">Card payments are scored as they happen. Sign in to review the ones that were held or declined.</p>
      @if (auth.expired()) {
        <p class="mt-3 rounded-lg border bg-card p-3 text-sm" role="status">Your session ended. Sign in again.</p>
      }
      <form class="mt-5 grid gap-4 rounded-lg border bg-card p-5" (submit)="send($event)" novalidate>
        <label class="grid gap-1.5 text-sm font-medium">
          Username
          <input hlmInput [formField]="fields.username" autocomplete="username" autocapitalize="none" spellcheck="false"
                 [attr.aria-invalid]="shows(fields.username)" [attr.aria-describedby]="shows(fields.username) ? 'username-error' : null" />
          @if (shows(fields.username)) {
            <span id="username-error" class="font-normal text-declined">Enter your username.</span>
          }
        </label>
        <label class="grid gap-1.5 text-sm font-medium">
          Password
          <input hlmInput type="password" [formField]="fields.password" autocomplete="current-password"
                 [attr.aria-invalid]="shows(fields.password)" [attr.aria-describedby]="shows(fields.password) ? 'password-error' : null" />
          @if (shows(fields.password)) {
            <span id="password-error" class="font-normal text-declined">Enter your password.</span>
          }
        </label>
        @if (problem()) {
          <p class="text-sm text-declined" role="alert">{{ problem() }}</p>
        }
        <button hlmBtn type="submit" [disabled]="busy()">{{ busy() ? 'Signing in…' : 'Sign in' }}</button>
      </form>
      <p class="mt-4 text-sm text-muted-foreground">
        Demo accounts, password <code>demo1234</code>:
        <button type="button" class="link py-1" (click)="fill('analyst')">analyst</button> reviews cases,
        <button type="button" class="link py-1" (click)="fill('admin')">admin</button> also changes rules.
      </p>
    </div>
  `,
})
export class SignInPage {
  protected readonly auth = inject(Auth);
  protected readonly busy = signal(false);
  protected readonly problem = signal('');

  private readonly model = signal({ username: '', password: '' });
  protected readonly fields = form(this.model, (path) => {
    required(path.username);
    required(path.password);
  });

  protected shows(field: typeof this.fields.username): boolean {
    return field().touched() && field().invalid();
  }

  protected fill(username: string): void {
    this.model.set({ username, password: 'demo1234' });
  }

  protected send(event: Event): void {
    event.preventDefault();
    void submit(this.fields, async () => {
      this.busy.set(true);
      this.problem.set('');
      try {
        await this.auth.signIn(this.model().username.trim(), this.model().password);
      } catch (error) {
        this.problem.set(problemFrom(error));
      }
      this.busy.set(false);
      return undefined;
    });
  }
}
