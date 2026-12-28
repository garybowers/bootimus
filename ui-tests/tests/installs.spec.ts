import type { Page } from '@playwright/test';
import { api, removeTestData, testSuffix } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openClientsSubtab, openTab, randomMAC, test } from './helpers';

const key = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGPKSBJm3gwfEc7jkWKOZT3KCHCXLe1sQTXEUmHyjhcl lab';

test.afterEach(async ({ request }) => removeTestData(request));

const modal = (page: Page) => page.locator('#deployment-profile-modal');

async function saved(page: Page, name: string) {
  return (await api(page, 'GET', 'deployment-profiles')).find((profile: any) => profile.name === name);
}

async function createProfile(page: Page, name: string) {
  await openClientsSubtab(page, 'deployment-profiles');
  await page.getByRole('button', { name: 'Add Deployment Profile' }).click();
  await modal(page).getByLabel('Name *').fill(name);
  await modal(page).getByLabel('Fill in the settings here').check();
  const first = modal(page).getByRole('group', { name: 'Account 1' });
  await first.getByLabel('Username').fill('ops');
  await expect(first.getByLabel('Administrator')).toBeChecked();
  await first.getByLabel('Password', { exact: true }).fill('correct horse');
  await first.getByLabel('SSH public keys').fill(key);
}

test('a profile holds several accounts and never shows a saved password', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `web-${testSuffix()}`;
  await createProfile(page, name);
  await modal(page).getByRole('button', { name: 'Add account' }).click();
  const second = modal(page).getByRole('group', { name: 'Account 2' });
  await expect(second.getByLabel('Username')).toBeFocused();
  await second.getByLabel('Username').fill('student');
  await second.getByLabel('Password', { exact: true }).fill('letmein');
  await expect(modal(page).getByRole('group', { name: 'Account 1' }).getByLabel('Password', { exact: true })).toHaveValue('correct horse');
  await modal(page).getByLabel('Extra packages').fill('htop\nvim');
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(modal(page)).toBeHidden();
  const profile = await saved(page, name);
  expect(profile.setup.accounts.map((account: any) => [account.username, account.admin, account.has_password])).toEqual([['ops', true, true], ['student', false, true]]);
  expect(JSON.stringify(profile)).not.toMatch(/letmein|correct horse|\$6\$/);

  const row = page.locator('#deployment-profiles-table tr', { hasText: name });
  await row.getByRole('button', { name: 'Edit' }).click();
  await expect(second.getByLabel('Password', { exact: true })).toHaveValue('');
  await expect(second.getByText('Saved. Leave empty to keep it.')).toBeVisible();
  await expect(modal(page).getByText('Changes apply to future installs only')).toBeVisible();
  await modal(page).getByRole('button', { name: 'Remove account 1' }).click();
  await modal(page).getByRole('group', { name: 'Account 1' }).getByLabel('Administrator').check();
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(modal(page)).toBeHidden();
  expect((await saved(page, name)).setup.accounts).toMatchObject([{ username: 'student', admin: true, has_password: true }]);
});

test('a duplicate keeps the saved passwords', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `base-${testSuffix()}`;
  await createProfile(page, name);
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(modal(page)).toBeHidden();
  await page.getByRole('button', { name: `Duplicate: ${name}` }).click();
  await expect(modal(page).getByRole('heading', { name: 'Duplicate Deployment Profile' })).toBeVisible();
  await expect(modal(page).getByLabel('Name *')).toHaveValue(`${name} copy`);
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(modal(page)).toBeHidden();
  expect((await saved(page, `${name} copy`)).setup.accounts[0].has_password).toBe(true);
  expect((await saved(page, name)).setup.accounts[0].has_password).toBe(true);
});

test('Windows and Linux ask for different things', async ({ page }) => {
  await loginAsAdmin(page);
  await createProfile(page, `win-${testSuffix()}`);
  await expect(modal(page).getByLabel('Product key', { exact: true })).toBeHidden();
  await modal(page).getByLabel('System', { exact: true }).selectOption('windows');
  await expect(modal(page).getByLabel('Product key', { exact: true })).toBeVisible();
  await expect(modal(page).getByLabel('Extra packages')).toBeHidden();
  await expect(modal(page).getByLabel('SSH public keys')).toBeHidden();
  await modal(page).getByLabel('Disk to install on').selectOption('named');
  await modal(page).getByLabel('Disk name').fill('/dev/sda');
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.locator('#notification-container')).toContainText('number');
  await expect(modal(page)).toBeVisible();
});

test('installing asks first, then reports what happened to each machine', async ({ page }) => {
  await loginAsAdmin(page);
  const suffix = testSuffix();
  const macs = [randomMAC(), randomMAC()];
  for (const [i, mac] of macs.entries()) await api(page, 'POST', 'clients', { mac_address: mac, name: `desk-${i}-${suffix}`, enabled: true });
  await openTab(page, 'clients');
  await page.evaluate(() => (window as any).loadClients());
  for (const i of [0, 1]) await page.getByRole('checkbox', { name: `desk-${i}-${suffix}` }).check();
  await page.locator('#clients-bulk-actions').getByRole('button', { name: 'Install' }).click();
  const dialog = page.locator('#install-modal');
  await expect(dialog.locator('#install-machines li')).toHaveText([`desk-0-${suffix}`, `desk-1-${suffix}`]);
  await expect(dialog.getByText('This erases the disk of every machine')).toBeVisible();
  await expect(dialog.getByLabel('Hostname')).toBeHidden();
  await dialog.getByRole('button', { name: 'Erase and install' }).click();
  await expect(dialog.getByRole('alert')).toContainText('choose an image');

  let sent: any;
  await page.route('**/api/installs/order', async route => {
    sent = route.request().postDataJSON();
    await route.fulfill({ json: { success: true, data: [{ mac: macs[0], id: 1, started: 'restarted' }, { mac: macs[1], name: `desk-1-${suffix}`, error: 'this client is disabled' }] } });
  });
  await page.locator('#install-modal').getByRole('button', { name: 'Cancel' }).click();
  await page.locator('#clients-bulk-actions').getByRole('button', { name: 'Install' }).click();
  await dialog.getByRole('button', { name: 'Erase and install' }).click();
  await expect(dialog.getByRole('alert')).toContainText(`desk-1-${suffix}: this client is disabled`);
  expect(sent).toMatchObject({ clients: macs, start: 'now' });
  await dialog.getByRole('button', { name: 'Erase and install' }).click();
  await expect.poll(() => sent.clients).toEqual([macs[1]]);
});

test('viewers cannot install or see install settings', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `hidden-${testSuffix()}`;
  await createProfile(page, name);
  await modal(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(modal(page)).toBeHidden();
  await page.evaluate(() => { localStorage.clear(); sessionStorage.clear(); });
  await page.context().clearCookies();
  await loginAsViewer(page);
  await openClientsSubtab(page, 'deployment-profiles');
  const row = page.locator('#deployment-profiles-table tr', { hasText: name });
  await expect(row).toContainText('Install settings');
  await expect(row.getByRole('button')).toHaveCount(0);
  expect((await saved(page, name)).setup).toBeUndefined();
});
