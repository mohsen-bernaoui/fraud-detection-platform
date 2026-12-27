import { Action, CaseStatus, Payment } from './models';

const euro = new Intl.NumberFormat('en-IE', { style: 'currency', currency: 'EUR' });
const regions = new Intl.DisplayNames(['en'], { type: 'region' });

export const money = (cents: number): string => euro.format(cents / 100);
export const country = (code: string): string => regions.of(code) ?? code;

/** One word for each decision, used everywhere. */
export const ACTION_LABEL: Record<Action, string> = {
  approve: 'Approved',
  review: 'Held',
  decline: 'Declined',
};

export const STATUS_LABEL: Record<CaseStatus, string> = {
  open: 'Open',
  fraud: 'Confirmed fraud',
  legitimate: 'Cleared as legitimate',
};

const CATEGORIES: Record<string, string> = {
  groceries: 'Groceries',
  restaurants: 'Restaurants',
  fuel: 'Fuel',
  electronics: 'Electronics',
  travel: 'Travel',
  gift_cards: 'Gift cards',
  crypto: 'Crypto',
  money_transfer: 'Money transfer',
};

export const category = (id: string): string => CATEGORIES[id] ?? id;

export const why = (payment: Payment): string => payment.reasons.map((r) => r.detail).join('. ');
