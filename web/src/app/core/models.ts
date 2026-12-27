export interface Reason {
  rule: string;
  detail: string;
  points: number;
}

export type Action = 'approve' | 'review' | 'decline';
export type CaseStatus = 'open' | 'fraud' | 'legitimate';
export type Verdict = Exclude<CaseStatus, 'open'>;

export interface Payment {
  id: string;
  merchant_id: string;
  merchant_category: string;
  card_token: string;
  card_last4: string;
  device_id: string;
  country: string;
  amount_cents: number;
  at: string;
  action: Action;
  score: number;
  reasons: Reason[];
  /** A trained model's estimate out of 100. Advisory, and missing when the engine could not be asked. */
  model_risk?: number;
  /** Missing when nobody has to look at the payment. */
  status?: CaseStatus;
  version?: number;
  resolved_by?: string;
  resolved_at?: string;
}

export interface Minute {
  at: string;
  approved: number;
  held: number;
  declined: number;
}

export interface Overview {
  minutes: Minute[];
  open: number;
  confirmed_fraud: number;
}

export interface Queue {
  items: Payment[];
  total: number;
}

export interface Rule {
  id: string;
  name: string;
  description: string;
  threshold_label: string;
  threshold: number;
  points: number;
  enabled: boolean;
  version: number;
}

export interface Outcome {
  approved: number;
  held: number;
  declined: number;
  frauds_caught: number;
  honest_flagged: number;
}

export interface WhatIf {
  sample: number;
  frauds_total: number;
  current: Outcome;
  proposed: Outcome;
}
