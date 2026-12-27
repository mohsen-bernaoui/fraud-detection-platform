import { Routes } from '@angular/router';

import { signedIn, signedOut } from './core/auth';

export const routes: Routes = [
  { path: 'sign-in', title: 'Sign in · Fraud Desk', canActivate: [signedOut], loadComponent: () => import('./pages/sign-in').then((m) => m.SignInPage) },
  { path: 'live', title: 'Live · Fraud Desk', canActivate: [signedIn], loadComponent: () => import('./pages/live').then((m) => m.LivePage) },
  { path: 'queue', title: 'Queue · Fraud Desk', canActivate: [signedIn], loadComponent: () => import('./pages/queue').then((m) => m.QueuePage) },
  { path: 'payments/:id', title: 'Payment · Fraud Desk', canActivate: [signedIn], loadComponent: () => import('./pages/payment').then((m) => m.PaymentPage) },
  { path: 'rules', title: 'Rules · Fraud Desk', canActivate: [signedIn], loadComponent: () => import('./pages/rules').then((m) => m.RulesPage) },
  { path: '**', redirectTo: 'live' },
];
