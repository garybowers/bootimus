import type { Page } from '@playwright/test';
import { expect, loginAsAdmin, loginAsViewer, test } from './helpers';

const sponsorPage = 'https://github.com/sponsors/garybowers';

async function openAbout(page: Page) {
  const loaded = page.waitForResponse('**/api/server-info');
  await page.locator('#sidebar-version').click();
  await loaded;
  await expect(page.locator('#about-modal')).toBeVisible();
}

async function withServerInfo(page: Page, change: (info: any) => void) {
  await page.route('**/api/server-info', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    change(body.data);
    await route.fulfill({ json: body });
  });
}

test('the title bar offers a way to support Bootimus before the language selector', async ({ page }) => {
  await loginAsAdmin(page);
  const support = page.locator('#main-header .header-support');
  await expect(support).toHaveAttribute('href', sponsorPage);
  await expect(support).toHaveAttribute('rel', 'noopener noreferrer');
  const [button, language] = [await support.boundingBox(), await page.locator('#lang-select').boundingBox()];
  expect(button!.x + button!.width).toBeLessThanOrEqual(language!.x);
  await page.setViewportSize({ width: 900, height: 800 });
  const small = await support.boundingBox();
  expect(small!.width).toBeLessThan(button!.width);
  expect(Math.min(small!.width, small!.height)).toBeGreaterThanOrEqual(24);
  await expect(page.getByRole('link', { name: /Support Bootimus/ })).toBeVisible();
  await page.selectOption('#lang-select', 'de');
  await expect(support).toContainText('Bootimus unterstützen');
});

test('the about window tells a release from a development build', async ({ page }) => {
  const commit = '0123456789abcdef0123456789abcdef01234567';
  await loginAsAdmin(page);
  await withServerInfo(page, (info) => {
    info.version = '9.8.7';
    info.build = { ...info.build, commit, commit_time: '2026-12-27T15:00:00Z', modified: false, release: true };
  });
  await openAbout(page);
  const details = page.locator('#about-details');
  await expect(details).toContainText('9.8.7');
  await expect(details.locator('.about-badge')).toHaveText(['Release']);
  await expect(details.locator('.about-commit')).toHaveAttribute('href', `https://github.com/garybowers/bootimus/commit/${commit}`);
  await expect(page.locator('#about-release-notes')).toHaveAttribute('href', 'https://github.com/garybowers/bootimus/releases/tag/v9.8.7');
  await page.evaluate(() => (window as any).closeModal('about-modal'));

  await page.unroute('**/api/server-info');
  await withServerInfo(page, (info) => {
    info.version = 'dev';
    info.build = { ...info.build, commit: '"><img src=x onerror=window.__xss=1>', modified: true, release: false };
  });
  await openAbout(page);
  await expect(details.locator('.about-badge')).toHaveText(['Development build', 'Local changes']);
  await expect(details.locator('.about-commit')).toHaveCount(0);
  await expect(page.locator('#about-release-notes')).toHaveAttribute('href', 'https://github.com/garybowers/bootimus/releases');
  expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();
});

test('copied details name the features but no addresses, paths or accounts', async ({ page }) => {
  await loginAsAdmin(page);
  await withServerInfo(page, (info) => {
    info.configuration.data_directory = '/srv/private-data';
    info.configuration.ldap_enabled = 'ldap.private.example';
    info.configuration.oidc_enabled = 'https://sso.private.example';
    info.configuration.admin_tls = 'Enabled (self-signed, SHA-256 private-fingerprint)';
    info.configuration.windows_smb = 'Requested but not running: private-error';
  });
  await openAbout(page);
  const features = page.locator('#about-features');
  await expect(features).toContainText('Admin HTTPS: on');
  await expect(features).toContainText('Windows shares: not working');
  await page.evaluate(() => { (window as any).copyText = async (text: string) => { (window as any).copied = text; }; });
  await page.locator('#about-copy').click();
  await expect(page.locator('#notification-container').getByText('Details copied.')).toBeVisible();
  const copied: string = await page.evaluate(() => (window as any).copied);
  expect(copied).toContain('LDAP on, Single sign-on on');
  expect(copied).toContain('Windows shares not working');
  expect(copied).toMatch(/Database: (SQLite|PostgreSQL)/);
  expect(copied).not.toMatch(/private/);
});

test('read-only users can use the about window, also at 320px', async ({ page }) => {
  await loginAsViewer(page);
  await openAbout(page);
  const about = page.locator('#about-modal .about-content');
  await expect(page.locator('#about-copy')).toBeEnabled();
  await expect(about.locator('.support-button')).toBeVisible();
  await expect(about.locator('.about-link')).toHaveCount(4);
  await page.setViewportSize({ width: 320, height: 640 });
  expect(await about.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
});

test('the about window shows known details while fresh ones load', async ({ page }) => {
  await loginAsAdmin(page);
  await expect(page.locator('#sidebar-version')).not.toHaveText('v...');
  let release = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/server-info', async (route) => { await held; await route.continue(); });
  await page.locator('#sidebar-version').click();
  await expect(page.locator('#about-details')).toContainText('SQLite');
  await expect(page.locator('#about-copy')).toBeEnabled();
  const loaded = page.waitForResponse('**/api/server-info');
  release();
  await loaded;
});

test('the about window opens without server details', async ({ page }) => {
  await page.route('**/api/server-info', (route) => route.fulfill({ status: 500, json: { success: false, error: 'down' } }));
  await loginAsAdmin(page);
  await openAbout(page);
  await expect(page.locator('#about-details')).toContainText('Server details could not be loaded.');
  await expect(page.locator('#about-copy')).toBeDisabled();
  await expect(page.locator('#about-modal .about-link').first()).toBeVisible();
});
