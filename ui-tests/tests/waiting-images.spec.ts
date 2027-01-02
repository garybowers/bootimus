import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Page } from '@playwright/test';
import { api, removeTestData, scan, setTheme, settle, testSuffix, themes, uploadImage } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, test } from './helpers';

test.afterEach(async ({ request }) => removeTestData(request));

const content = Buffer.alloc(4096, 7);
const sha256 = createHash('sha256').update(content).digest('hex');
let server: Server;
let origin: string;

test.beforeAll(async () => {
  server = createServer((_, res) => res.end(content));
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

test.afterAll(() => { server.close(); });

const dialog = (page: Page) => page.locator('#config-import-modal');
const onPage = (page: Page) => page.locator('#images-subtab .waiting-images');

async function importImages(page: Page, entries: string) {
  await openTab(page, 'settings');
  await page.getByLabel('Configuration file to import').setInputFiles({ name: 'site.yaml', mimeType: 'application/yaml', buffer: Buffer.from(`version: 1\nimages:\n${entries}`) });
  await page.getByRole('button', { name: 'Review Import' }).click();
  await expect(dialog(page)).toContainText('the file is not on this server');
  await expect(dialog(page).locator('.waiting-images')).toBeHidden();
  await dialog(page).getByRole('button', { name: 'Apply Changes' }).click();
  await expect(dialog(page).locator('.waiting-images')).toBeVisible();
}

const entry = (name: string, extra = '') => `  - {filename: ${name}.iso, name: ${name}, enabled: true, description: kept${extra}}\n`;

async function image(page: Page, name: string) {
  return (await api(page, 'GET', 'images')).find((i: any) => i.filename === `${name}.iso`);
}

test('a missing ISO is downloaded from the import dialog', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `wait-${testSuffix()}`;
  await importImages(page, entry(name, `, source_url: "${origin}/${name}.iso", sha256: ${sha256}`));
  const row = dialog(page).locator('.waiting-images').getByRole('listitem').filter({ hasText: name });
  await expect(row).toContainText(`${name}.iso`);
  await expect(row).toContainText(sha256);
  await expect(row.getByLabel('Download address')).toHaveValue(`${origin}/${name}.iso`);
  await row.getByRole('button', { name: `Download: ${name}` }).click();
  await expect(row).toBeHidden({ timeout: 20_000 });
  const stored = await image(page, name);
  expect(stored).toMatchObject({ checksum: sha256, checksum_verified: true, description: 'kept', size: content.length });
  expect(stored.pending).toBeUndefined();
});

test('a download that is not the same ISO is only used when asked', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `other-${testSuffix()}`;
  await importImages(page, entry(name, `, sha256: ${'ab'.repeat(32)}`));
  await dialog(page).locator('#config-import-close').click();
  await openTab(page, 'images');
  const row = onPage(page).getByRole('listitem').filter({ hasText: name });
  await row.getByRole('button', { name: `Download: ${name}` }).click();
  await expect(page.getByText('there is no download address for this ISO')).toBeVisible();
  await row.getByRole('button', { name: `Look Again: ${name}` }).click();
  await expect(page.getByText('There is no file at')).toBeVisible();

  await row.getByLabel('Download address').fill(`${origin}/new.iso`);
  await row.getByRole('button', { name: `Download: ${name}` }).click();
  await expect(row).toContainText('SHA-256 mismatch', { timeout: 20_000 });
  await expect(row.getByLabel('Download address')).toHaveValue(`${origin}/new.iso`);
  await row.getByRole('button', { name: `Use It Anyway: ${name}` }).click();
  await expect(row).toBeHidden({ timeout: 20_000 });
  expect(await image(page, name)).toMatchObject({ checksum: sha256, source_url: `${origin}/new.iso` });
});

test('a copied ISO is checked, and all can be prepared at once', async ({ page }) => {
  await loginAsAdmin(page);
  const suffix = testSuffix();
  const [first, second, third] = ['one', 'two', 'three'].map(part => `${part}-${suffix}`);
  await importImages(page, entry(first, `, source_url: "${origin}/a.iso"`) + entry(second, `, source_url: "${origin}/b.iso"`) + entry(third));
  await dialog(page).locator('#config-import-close').click();
  await openTab(page, 'images');
  await expect(onPage(page).getByRole('heading')).toHaveText('Images waiting for their ISO: 3');
  await onPage(page).getByRole('button', { name: 'Prepare All' }).click();
  await expect(page.getByText(`These need an address or a copied file: ${third}.iso.`)).toBeVisible();
  await expect(onPage(page).getByRole('listitem')).toHaveCount(1, { timeout: 20_000 });
  await uploadImage(page, `${third}.iso`);
  await expect.poll(async () => (await image(page, third)).pending).toBeUndefined();
  await page.reload();
  await openTab(page, 'images');
  await expect(onPage(page)).toBeHidden();
});

test('the download address of an image can be changed', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `address-${testSuffix()}`;
  await uploadImage(page, `${name}.iso`);
  await openTab(page, 'images');
  await page.evaluate(filename => (window as any).loadImages().then(() => (window as any).showImagePropertiesModal(filename)), `${name}.iso`);
  const properties = page.locator('#image-properties-modal');
  await properties.getByLabel('Download address').fill('https://user:secret@example.org/a.iso?token=secret');
  await page.evaluate(() => (window as any).saveImageProperties());
  await expect.poll(async () => (await image(page, name)).source_url).toBe('https://example.org/a.iso');
});

test('the panel is accessible, and a viewer cannot use it', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `view-${testSuffix()}`;
  await importImages(page, entry(name, `, source_url: "${origin}/a.iso", sha256: ${sha256}`) + entry(`${name}-b`));
  for (const theme of themes) {
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page, { include: '#config-import-modal' })).toEqual([]);
    if (process.env.WAITING_SHOTS) await page.screenshot({ path: `${process.env.WAITING_SHOTS}/dialog-${theme}.png` });
  }
  await dialog(page).locator('#config-import-close').click();
  await openTab(page, 'images');
  await settle(page);
  expect(await scan(page, { include: '#images-tab' })).toEqual([]);
  if (process.env.WAITING_SHOTS) await page.screenshot({ path: `${process.env.WAITING_SHOTS}/page.png` });

  await page.evaluate(() => localStorage.clear());
  await page.reload();
  await loginAsViewer(page);
  await openTab(page, 'images');
  await expect(onPage(page)).toContainText(name);
  await expect(onPage(page).getByRole('button')).toHaveCount(0);
  await expect(onPage(page).getByRole('textbox')).toHaveCount(0);
  const status = await page.evaluate(async () => (await (window as any).authFetch('/api/images/prepare', { method: 'POST', body: '{"all":true}' })).status);
  expect(status).toBe(403);
});
