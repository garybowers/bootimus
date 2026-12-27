import type { Page } from '@playwright/test';
import { expect, loginAsAdmin, test } from './helpers';

async function openAboutWith(page: Page, sponsors: unknown[]) {
  await page.route('**/sponsors/sponsors.json', (route) => route.fulfill({ json: { sponsors } }));
  await page.route('**/sponsors/example.png', (route) => route.fulfill({ path: '../web/static/favicon.png' }));
  await loginAsAdmin(page);
  await page.locator('#sidebar-version').click();
  await expect(page.locator('#about-modal')).toBeVisible();
  await expect(page.locator('#about-modal a[href="https://github.com/sponsors/garybowers"]')).toBeVisible();
}

test('the about box hides the sponsors section when nobody is listed', async ({ page }) => {
  const loaded = page.waitForResponse('**/sponsors/sponsors.json');
  await openAboutWith(page, []);
  await loaded;
  await expect(page.locator('#about-sponsors')).toBeHidden();
});

test('the about box lists current app sponsors only', async ({ page }) => {
  await openAboutWith(page, [
    { name: 'Example Ltd', url: 'https://example.com/', logo: 'example.png', show: ['app', 'website'] },
    { name: '<img src=x onerror=window.__xss=1>', show: ['app'], until: '2999-01-01' },
    { name: 'Website Only', show: ['website'] },
    { name: 'Long Gone', show: ['app'], until: '2020-01-01' },
    { name: 'Bad Link', url: 'javascript:window.__xss=1', show: ['app'] },
  ]);
  const section = page.locator('#about-sponsors');
  await expect(section).toBeVisible();
  await expect(section.locator('.sponsor')).toHaveCount(3);
  await expect(section.locator('a')).toHaveCount(1);
  await expect(section.locator('a')).toHaveAttribute('href', 'https://example.com/');
  await expect(section.locator('a')).toHaveAttribute('rel', 'sponsored noopener noreferrer');
  await expect(section.locator('img')).toHaveCount(1);
  await expect(section.locator('img')).toHaveAttribute('alt', 'Example Ltd');
  await expect(section).toContainText('<img src=x');
  await expect(section).not.toContainText('Website Only');
  await expect(section).not.toContainText('Long Gone');
  expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();
  await page.locator('#about-modal .modal-content').screenshot({ path: 'test-results/about-sponsors.png' });
});
