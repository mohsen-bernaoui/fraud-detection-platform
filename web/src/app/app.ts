import { Component, ElementRef, effect, inject, untracked, viewChild } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';
import { filter, map } from 'rxjs';

import { Auth } from './core/auth';
import { LiveFeed } from './core/live';
import { OverviewStore } from './core/overview';

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, HlmButton],
  template: `
    <a class="skip" href="#main" (click)="skip($event)">Skip to content</a>
    @if (auth.session(); as session) {
      <header class="border-b bg-card">
        <div class="mx-auto flex max-w-6xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-2">
          <a class="py-1 font-semibold" routerLink="/live">Fraud Desk</a>
          <nav class="flex gap-1 text-sm" aria-label="Main">
            @for (link of links; track link.path) {
              <a [routerLink]="link.path" routerLinkActive="bg-accent font-semibold underline underline-offset-4" ariaCurrentWhenActive="page" class="rounded-md px-2.5 py-1.5">
                {{ link.name }}
                @if (link.path === '/queue' && overview.open()) {
                  <span class="ml-1 inline-block rounded-full bg-muted px-1.5 text-xs">{{ overview.open() }}<span class="sr-only"> open</span></span>
                }
              </a>
            }
          </nav>
          <p class="ml-auto flex items-center gap-3 text-sm">
            <span class="text-muted-foreground">{{ session.username }}</span>
            <button hlmBtn variant="outline" size="sm" type="button" (click)="auth.signOut()">Sign out</button>
          </p>
        </div>
      </header>
    }
    <main #main id="main" tabindex="-1" class="mx-auto max-w-6xl px-4 py-5">
      <router-outlet />
    </main>
    <footer class="mx-auto max-w-6xl px-4 pb-6 text-xs text-muted-foreground" [class.text-center]="!auth.session()">
      A demonstration. Every card, payment and merchant here is simulated.
    </footer>
  `,
})
export class App {
  protected readonly auth = inject(Auth);
  protected readonly overview = inject(OverviewStore);
  private readonly feed = inject(LiveFeed);
  private readonly router = inject(Router);
  private readonly main = viewChild.required<ElementRef<HTMLElement>>('main');

  protected readonly links = [
    { path: '/live', name: 'Live' },
    { path: '/queue', name: 'Queue' },
    { path: '/rules', name: 'Rules' },
  ];

  private readonly path = toSignal(
    this.router.events.pipe(
      filter((event) => event instanceof NavigationEnd),
      map((event) => event.urlAfterRedirects.split('?')[0]),
    ),
  );

  constructor() {
    effect(() => {
      const token = this.auth.session()?.token;
      untracked(() => (token ? this.feed.start(token) : this.feed.stop()));
    });
    // On a new page focus moves to the content, so keyboard and screen reader users start there.
    let visited = false;
    effect(() => {
      if (!this.path()) return;
      if (visited) untracked(() => this.main().nativeElement.focus({ preventScroll: true }));
      visited = true;
    });
  }

  /** With a base address, a plain "#main" link would reload the app. */
  protected skip(event: Event): void {
    event.preventDefault();
    this.main().nativeElement.focus();
  }
}
