import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  // The tests share one running platform, so they run one after another.
  workers: 1,
  timeout: 60_000,
  expect: { timeout: 20_000 },
  forbidOnly: !!process.env['CI'],
  retries: 0,
  use: {
    baseURL: process.env['BASE_URL'] ?? 'http://127.0.0.1:8400',
    // Set BROWSER_CHANNEL=msedge to use an installed browser instead of downloading one.
    channel: process.env['BROWSER_CHANNEL'] || undefined,
    trace: 'retain-on-failure',
  },
});
