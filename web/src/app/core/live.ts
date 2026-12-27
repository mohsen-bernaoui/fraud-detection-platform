import { Injectable, inject, signal } from '@angular/core';

import { Auth } from './auth';
import { Payment } from './models';

const KEPT = 40;
const RETRY_MS = 2000;

/** Splits a server-sent event buffer into complete payments and the unfinished rest. */
export function readEvents(buffer: string): { payments: Payment[]; rest: string } {
  const blocks = buffer.split('\n\n');
  const rest = blocks.pop() ?? '';
  const payments = blocks
    .filter((block) => block.startsWith('data: '))
    .map((block) => JSON.parse(block.slice('data: '.length)) as Payment);
  return { payments, rest };
}

/**
 * The live stream. It is read with fetch rather than EventSource so that the token travels in a
 * header and never in a URL.
 */
@Injectable({ providedIn: 'root' })
export class LiveFeed {
  private readonly auth = inject(Auth);

  /** Newest first. */
  readonly arrived = signal<Payment[]>([]);
  readonly lost = signal(false);

  private abort?: AbortController;

  start(token: string): void {
    this.stop();
    this.abort = new AbortController();
    void this.run(token, this.abort.signal);
  }

  stop(): void {
    this.abort?.abort();
    this.arrived.set([]);
    this.lost.set(false);
  }

  private async run(token: string, signal: AbortSignal): Promise<void> {
    while (!signal.aborted) {
      try {
        const response = await fetch('/api/live', { headers: { Authorization: `Bearer ${token}` }, signal });
        if (response.status === 401) return this.auth.signOut(true);
        if (!response.ok || !response.body) throw new Error(`live stream: ${response.status}`);
        this.lost.set(false);
        await this.read(response.body);
        // The server ends a stream now and then; reconnecting at once is normal.
      } catch {
        if (signal.aborted) return;
        this.lost.set(true);
        await new Promise((resolve) => setTimeout(resolve, RETRY_MS));
      }
    }
  }

  private async read(body: ReadableStream<Uint8Array>): Promise<void> {
    const reader = body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    for (;;) {
      const { value, done } = await reader.read();
      if (done) return;
      const { payments, rest } = readEvents(buffer + decoder.decode(value, { stream: true }));
      buffer = rest;
      if (payments.length) this.arrived.update((old) => [...payments.reverse(), ...old].slice(0, KEPT));
    }
  }
}
