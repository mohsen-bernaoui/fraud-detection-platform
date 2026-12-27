// Against the whole platform: docker compose up --build, then npm test.
import AxeBuilder from '@axe-core/playwright';
import { Page, expect, test } from '@playwright/test';

const PASSWORD = process.env['DEMO_PASSWORD'] ?? 'demo1234';
let problems: string[] = [];

test.beforeEach(({ page }) => {
  problems = [];
  page.on('pageerror', (error) => problems.push(String(error)));
  page.on('console', (message) => message.type() === 'error' && problems.push(message.text()));
});

async function signIn(page: Page, user: string) {
  await page.goto('/');
  await page.getByLabel('Username').fill(user);
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { name: 'Live payments' })).toBeVisible();
}

async function accessible(page: Page) {
  for (const colorScheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme });
    // Colours fade between themes; a scan taken halfway measures neither of them.
    await page.waitForFunction(() => !document.getAnimations().some((a) => a instanceof CSSTransition));
    const { violations } = await new AxeBuilder({ page }).analyze();
    expect(violations.map((v) => `${colorScheme} ${v.id}: ${v.nodes[0]?.target}`)).toEqual([]);
  }
  await page.emulateMedia({ colorScheme: 'light' });
}

test('a wrong password is refused and a private page asks to sign in', async ({ page }) => {
  await page.goto('/queue');
  await expect(page).toHaveURL(/sign-in/);
  await accessible(page);
  await page.getByLabel('Username').fill('analyst');
  await page.getByLabel('Password').fill('wrong');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('alert')).toContainText('Wrong username or password');
  // The refused attempt is the one error the browser may log.
  expect(problems.filter((p) => !p.includes('401'))).toEqual([]);
});

test('an attack shows up live, is judged by an analyst, and the card gets blocked', async ({ page }) => {
  await signIn(page, 'analyst');
  await page.getByRole('button', { name: /Launch card testing/ }).click();
  await expect(page.getByRole('status').filter({ hasText: 'attack started' })).toBeVisible();
  // Declines arrive over the live stream without a reload.
  await expect(page.getByRole('cell', { name: /different cards from this device/ }).first()).toBeVisible();
  await accessible(page);

  await page.getByRole('link', { name: /^Queue/ }).click();
  await expect(page.getByRole('table', { name: 'Open cases' })).toBeVisible();
  await accessible(page);
  const row = page.getByRole('row', { name: /different cards from this device/ }).first();
  await row.getByRole('link').click();
  await expect(page.getByRole('heading', { level: 1 })).toContainText('card ending');
  await accessible(page);

  await page.getByRole('button', { name: 'Confirm fraud' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'now blocked' })).toBeVisible();
  await expect(page.getByText('Confirmed fraud by analyst')).toBeVisible();
  await page.getByRole('button', { name: 'Next open case' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  expect(problems).toEqual([]);
});

test('an analyst can preview a rule but only an admin can save it', async ({ page }) => {
  await signIn(page, 'analyst');
  await page.getByRole('link', { name: 'Rules' }).click();
  const velocity = page.getByRole('region', { name: 'Many payments at once' });
  await expect(velocity).toBeVisible();
  await expect(velocity.getByRole('button', { name: /Save/ })).toHaveCount(0);
  await velocity.getByLabel('Payments in 10 minutes').fill('3');
  await velocity.getByRole('button', { name: /Preview effect/ }).click();
  await expect(velocity.getByRole('table')).toContainText('more');
  await accessible(page);

  for (const bad of ['0', '2.5', '']) {
    await velocity.getByLabel('Payments in 10 minutes').fill(bad);
    await expect(velocity.getByText('Enter a whole number from 1')).toBeVisible();
    await expect(velocity.getByRole('button', { name: /Preview effect/ })).toBeDisabled();
  }

  await page.getByRole('button', { name: 'Sign out' }).click();
  await signIn(page, 'admin');
  await page.getByRole('link', { name: 'Rules' }).click();
  const points = velocity.getByLabel('Points');
  const before = await points.inputValue();
  await points.fill(String(Number(before) + 1));
  await velocity.getByRole('button', { name: /Save/ }).click();
  await expect(velocity.getByRole('status')).toContainText('Saved');
  await points.fill(before);
  await velocity.getByRole('button', { name: /Save/ }).click();
  await expect(velocity.getByRole('status')).toContainText('Saved');
  expect(problems).toEqual([]);
});

test('the keyboard can skip to the content and focus follows navigation', async ({ page }) => {
  await signIn(page, 'analyst');
  await page.keyboard.press('Tab');
  await page.getByRole('link', { name: 'Skip to content' }).press('Enter');
  await expect(page.locator('main')).toBeFocused();
  await page.getByRole('link', { name: 'Rules' }).press('Enter');
  await expect(page.locator('main')).toBeFocused();
});
