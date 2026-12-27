import { httpResource } from '@angular/common/http';
import { DestroyRef, Injectable, computed, inject } from '@angular/core';

import { Auth } from './auth';
import { Overview } from './models';

const REFRESH_MS = 5000;

/** Counts and the last half hour, shared by the navigation and the live page. */
@Injectable({ providedIn: 'root' })
export class OverviewStore {
  private readonly auth = inject(Auth);

  readonly data = httpResource<Overview>(() => (this.auth.session() ? '/api/overview' : undefined));
  readonly open = computed(() => (this.data.hasValue() ? this.data.value().open : null));

  constructor() {
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') this.data.reload();
    }, REFRESH_MS);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }
}
