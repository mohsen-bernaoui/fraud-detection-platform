import { Payment } from './core/models';
import { readEvents } from './core/live';
import { merge } from './pages/live';
import { niceMax } from './ui/flag-chart';
import { change } from './ui/what-if-result';

const payment = (id: string, at: string, action: Payment['action'] = 'approve') => ({ id, at, action }) as Payment;

describe('live stream', () => {
  it('keeps an unfinished event for the next chunk and ignores heartbeats', () => {
    const first = readEvents(': connected\n\ndata: {"id":"a"}\n\ndata: {"id":');
    expect(first.payments.map((p) => p.id)).toEqual(['a']);
    const second = readEvents(first.rest + '"b"}\n\n: still here\n\n');
    expect(second.payments.map((p) => p.id)).toEqual(['b']);
    expect(second.rest).toBe('');
  });

  it('shows each payment once, newest first, and can hide approved ones', () => {
    const loaded = [payment('1', '2026-01-01T10:00:00Z'), payment('2', '2026-01-01T10:00:01Z', 'decline')];
    const streamed = [payment('3', '2026-01-01T10:00:02Z'), payment('2', '2026-01-01T10:00:01Z', 'decline')];
    expect(merge(loaded, streamed, false).map((p) => p.id)).toEqual(['3', '2', '1']);
    expect(merge(loaded, streamed, true).map((p) => p.id)).toEqual(['2']);
  });
});

describe('figures', () => {
  it('rounds the chart up to a number whose half is whole', () => {
    expect([niceMax(0), niceMax(5), niceMax(13), niceMax(1200)]).toEqual([4, 8, 20, 1500]);
  });

  it('words a difference instead of relying on colour', () => {
    expect([change(3, 3), change(3, 9), change(9, 3)]).toEqual(['No change', '6 more', '6 fewer']);
  });
});
