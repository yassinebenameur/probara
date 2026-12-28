import { createServer, type Server } from 'node:http';
import { expect, test, type Page } from '@playwright/test';
import { collectPageErrors, type PageErrors } from './page-errors';

const username = 'e2e-admin';
const password = 'E2e-browser-password-0123';
const monitorName = 'E2E mock target';
const pageTitle = 'E2E status';
const targetUrl = `http://127.0.0.1:${process.env.E2E_TARGET_PORT}/health`;

let target: Server;
let targetHits = 0;

test.describe.configure({ mode: 'serial' });

test.beforeAll(async () => {
  target = createServer((_request, response) => {
    targetHits += 1;
    response.end('ok');
  });
  await new Promise<void>((resolve) => target.listen(Number(process.env.E2E_TARGET_PORT), '127.0.0.1', resolve));
});

test.afterAll(() => {
  target.close();
});

async function signIn(page: Page, errors: PageErrors) {
  await page.getByLabel('Username').fill(username);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Continue to dashboard' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
  errors.signedIn = true;
}

async function signOut(page: Page, errors: PageErrors) {
  errors.signedIn = false;
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Admin sign in' })).toBeVisible();
}

test('first admin, monitor, status page, sign out', async ({ page, context }) => {
  const errors = await collectPageErrors(context);
  const nav = page.getByRole('navigation', { name: 'Main' });

  await test.step('create the first administrator', async () => {
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Create first admin' })).toBeVisible();
    await page.getByLabel('Username').fill(username);
    await page.getByLabel('Password', { exact: true }).fill(password);
    await page.getByLabel('Confirm password').fill(password);
    await page.getByLabel('Setup code').fill(process.env.E2E_SETUP_CODE ?? '');
    await page.getByRole('button', { name: 'Create admin and continue' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
    errors.signedIn = true;
  });

  await test.step('sign out and in again', async () => {
    await signOut(page, errors);
    await signIn(page, errors);
  });

  await test.step('create an HTTP monitor', async () => {
    await page.getByRole('link', { name: 'Add monitor' }).click();
    await page.getByRole('searchbox', { name: 'Search monitor types' }).fill('http');
    await page.getByRole('button', { name: /^HTTP/ }).click();
    await page.getByLabel('Monitor name').fill(monitorName);
    await page.getByRole('textbox', { name: 'URL' }).fill(targetUrl);
    await page.getByRole('button', { name: 'Create monitor' }).click();
    await expect(page.getByRole('heading', { level: 1, name: monitorName })).toBeVisible();
  });

  await test.step('the monitor is listed and turns up', async () => {
    await nav.getByRole('link', { name: 'Monitors' }).click();
    const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: monitorName }) });
    await expect(row).toBeVisible();
    await expect(row.getByRole('img', { name: 'Up', exact: true })).toBeVisible({ timeout: 60_000 });
    expect(targetHits).toBeGreaterThan(0);
  });

  await test.step('open its detail page', async () => {
    // On a wide screen a click on the row previews; the preview links on.
    await page.getByRole('link', { name: monitorName }).click();
    await page.getByRole('link', { name: 'View details' }).click();
    await expect(page).toHaveURL(/\/monitors\/[0-9a-f-]{36}$/);
    await expect(page.getByRole('heading', { level: 1, name: monitorName })).toBeVisible();
    await expect(page.getByText(targetUrl).first()).toBeVisible();
  });

  await test.step('create a status page with it', async () => {
    await nav.getByRole('link', { name: 'Status pages' }).click();
    await page.getByRole('link', { name: 'New status page' }).click();
    await page.getByRole('textbox', { name: 'Title', exact: true }).fill(pageTitle);
    await page.getByLabel('Section title').fill('Core services');
    await page.getByRole('button', { name: 'Add monitors' }).click();
    await page.getByRole('option', { name: monitorName }).click();
    await page.getByRole('button', { name: 'Done' }).click();
    await page.getByRole('button', { name: 'Create status page' }).click();
    await expect(page).toHaveURL(/\/status-pages\/[0-9a-f-]{36}$/);
  });

  await test.step('open the public page', async () => {
    await nav.getByRole('link', { name: 'Status pages' }).click();
    const opened = context.waitForEvent('page');
    await page.getByRole('link', { name: `Open the public page of ${pageTitle}` }).click();
    const publicPage = await opened;
    await expect(publicPage).toHaveURL(`${process.env.E2E_STATUS_PAGE_URL}/public/status/e2e-status`);
    await expect(publicPage.getByRole('heading', { level: 1 })).toContainText(pageTitle);
    // The markup also carries a hidden kiosk view of the same monitors.
    await expect(publicPage.getByText(monitorName).filter({ visible: true }).first()).toBeVisible();
    await expect(publicPage.getByText('Core services').filter({ visible: true }).first()).toBeVisible();
    await publicPage.close();
  });

  await test.step('sign out', async () => {
    await signOut(page, errors);
    await page.goto('/monitors');
    await expect(page).toHaveURL(/\/login/);
  });

  expect(errors.list).toEqual([]);
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true });

  // main clips its horizontal overflow, so the document alone would look fine
  // with content cut off; scrollWidth still counts what is clipped.
  async function expectNoHorizontalOverflow(page: Page) {
    const widths = await page.evaluate(() =>
      [document.documentElement, document.querySelector('main')].map((element) => ({
        element: element?.tagName,
        content: element?.scrollWidth,
        visible: element?.clientWidth,
      })),
    );
    for (const { element, content, visible } of widths) {
      expect(content, `${element} content width on ${page.url()}`).toBeLessThanOrEqual(visible ?? 0);
    }
  }

  test('dashboard and monitors fit', async ({ page, context }) => {
    const errors = await collectPageErrors(context);
    await page.goto('/login');
    await signIn(page, errors);
    await expect(page.getByRole('heading', { name: 'All 1 monitor up' })).toBeVisible();
    await expect(page.getByRole('status', { name: /^Loading/ })).toHaveCount(0);
    await expectNoHorizontalOverflow(page);

    await page.getByRole('button', { name: 'Open navigation' }).click();
    await page.getByRole('dialog', { name: 'Navigation' }).getByRole('link', { name: 'Monitors' }).click();
    await expect(page.getByRole('link', { name: monitorName })).toBeVisible();
    await expectNoHorizontalOverflow(page);

    expect(errors.list).toEqual([]);
  });
});
