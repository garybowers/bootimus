import { readFile } from 'node:fs/promises';
import type { Page } from '@playwright/test';
import { api, removeTestData, testSuffix } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, randomMAC, test } from './helpers';

test.afterEach(async ({ request }) => removeTestData(request));

const panel = (page: Page) => page.locator('#config-import-modal');

async function review(page: Page, text: string) {
  await page.getByLabel('Configuration file to import').setInputFiles({ name: 'site.yaml', mimeType: 'application/yaml', buffer: Buffer.from(text) });
  await page.getByRole('button', { name: 'Review Import' }).click();
  await expect(panel(page)).toBeVisible();
}

async function groupNames(page: Page) {
  return (await api(page, 'GET', 'client-groups')).map((group: any) => group.name);
}

test('the export downloads one YAML file', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'settings');
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Export Configuration' }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe('bootimus-export.yaml');
  const text = await readFile((await file.path())!, 'utf8');
  expect(text).toContain('version: 1');
  expect(text).not.toContain('auto_install_files:');
});

test('an import is reviewed first, then applied', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `lab-${testSuffix()}`;
  const mac = randomMAC();
  await openTab(page, 'settings');
  await review(page, `version: 1
client_groups:
  - name: ${name}
clients:
  - mac: ${mac}
    name: ${name}-01
    group: ${name}
    bmc: {host: 192.0.2.9, username: root}
secrets_omitted: [clients/${mac}/bmc_password]
`);
  await expect(panel(page).getByRole('status')).toContainText('2 to add');
  await expect(panel(page).getByRole('heading', { name: 'Client groups' })).toBeVisible();
  await expect(panel(page)).toContainText(`${name}-01: enter the BMC password.`);
  expect(await groupNames(page)).not.toContain(name);

  await panel(page).getByRole('button', { name: 'Apply Changes' }).click();
  await expect(panel(page).getByRole('status')).toHaveText('The configuration was imported.');
  await expect(panel(page).getByRole('button', { name: 'Close' }).last()).toBeFocused();
  await expect(panel(page)).toContainText(`${name}-01: enter the BMC password.`);
  await expect(panel(page).getByRole('button', { name: 'Apply Changes' })).toBeHidden();
  expect(await groupNames(page)).toContain(name);
});

test('items that are not in the file are only deleted when asked', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `gone-${testSuffix()}`;
  await openTab(page, 'settings');
  const exported = await page.evaluate(async () => (await (window as any).authFetch('/api/config/export')).text());
  await api(page, 'POST', 'client-groups', { name, enabled: true });
  await review(page, exported);
  await expect(panel(page).getByRole('status')).toHaveText('This server already matches the file.');
  await expect(panel(page).getByRole('button', { name: 'Apply Changes' })).toBeHidden();

  await panel(page).getByLabel('Also delete items that are not in the file (1)').check();
  await expect(panel(page).getByRole('status')).toContainText('1 to delete');
  await expect(panel(page).getByRole('listitem').filter({ hasText: name })).toContainText('Delete');
  await panel(page).getByRole('button', { name: 'Cancel' }).click();
  expect(await groupNames(page)).toContain(name);

  await review(page, exported);
  await expect(panel(page).getByRole('checkbox')).not.toBeChecked();
  await panel(page).getByRole('checkbox').check();
  await panel(page).getByRole('button', { name: 'Apply and Delete 1' }).click();
  await expect(panel(page).getByRole('status')).toHaveText('The configuration was imported.');
  expect(await groupNames(page)).not.toContain(name);
});

test('a change made during the review is shown before anything is applied', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `late-${testSuffix()}`;
  await openTab(page, 'settings');
  await review(page, `version: 1\nclient_groups:\n  - name: ${name}\n    description: new\n`);
  await api(page, 'POST', 'client-groups', { name, enabled: true, description: 'old' });
  await panel(page).getByRole('button', { name: 'Apply Changes' }).click();
  await expect(panel(page).getByRole('status')).toContainText('1 to change');
  await expect(panel(page)).toContainText('description');
  const group = (await api(page, 'GET', 'client-groups')).find((g: any) => g.name === name);
  expect(group.description).toBe('old');
});

test('a file with mistakes shows them and cannot be applied', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'settings');
  await page.getByRole('button', { name: 'Review Import' }).click();
  await expect(page.getByText('Choose a configuration file first.')).toBeVisible();

  await review(page, 'version: 1\nclients:\n  - mac: "<img src=x onerror=alert(1)>"\n');
  await expect(panel(page).getByRole('status')).toHaveText('This file cannot be imported. Nothing was changed.');
  await expect(panel(page)).toContainText('clients/<img src=x onerror=alert(1)>: this is not a MAC address');
  await expect(panel(page).getByRole('button', { name: 'Apply Changes' })).toBeHidden();
  await expect(panel(page).getByRole('checkbox')).toBeHidden();
});

test('a viewer cannot export or import the configuration', async ({ page }) => {
  await loginAsViewer(page);
  const statuses = await page.evaluate(async () => {
    const fetchAs = (window as any).authFetch;
    return [
      (await fetchAs('/api/config/export')).status,
      (await fetchAs('/api/config/import/preview', { method: 'POST' })).status,
      (await fetchAs('/api/config/import', { method: 'POST' })).status,
    ];
  });
  expect(statuses).toEqual([403, 403, 403]);
});
