import { HttpClient, HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, firstValueFrom, throwError } from 'rxjs';

export interface Session {
  token: string;
  username: string;
  role: 'analyst' | 'admin';
}

const KEY = 'fraud-desk.session';

function stored(): Session | null {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as Session | null;
  } catch {
    return null;
  }
}

@Injectable({ providedIn: 'root' })
export class Auth {
  private readonly http = inject(HttpClient);
  private readonly router = inject(Router);

  readonly session = signal<Session | null>(stored());
  readonly isAdmin = computed(() => this.session()?.role === 'admin');
  /** Set when a session ended on its own, so the sign-in page can say why. */
  readonly expired = signal(false);

  async signIn(username: string, password: string): Promise<void> {
    const session = await firstValueFrom(this.http.post<Session>('/api/auth/login', { username, password }));
    sessionStorage.setItem(KEY, JSON.stringify(session));
    this.expired.set(false);
    this.session.set(session);
    await this.router.navigateByUrl('/live');
  }

  signOut(expired = false): void {
    sessionStorage.removeItem(KEY);
    this.expired.set(expired);
    this.session.set(null);
    void this.router.navigateByUrl('/sign-in');
  }
}

export const authInterceptor: HttpInterceptorFn = (request, next) => {
  if (!request.url.startsWith('/api/') || request.url === '/api/auth/login') return next(request);
  const auth = inject(Auth);
  const token = auth.session()?.token;
  return next(token ? request.clone({ setHeaders: { Authorization: `Bearer ${token}` } }) : request).pipe(
    catchError((error: HttpErrorResponse) => {
      if (error.status === 401) auth.signOut(true);
      return throwError(() => error);
    }),
  );
};

export const signedIn: CanActivateFn = () =>
  inject(Auth).session() ? true : inject(Router).createUrlTree(['/sign-in']);

export const signedOut: CanActivateFn = () =>
  inject(Auth).session() ? inject(Router).createUrlTree(['/live']) : true;
