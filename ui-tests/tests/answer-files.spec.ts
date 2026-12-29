import type { Page } from '@playwright/test';
import { api, removeTestData, scan, settle, testSuffix, uploadImage } from './accessibility-helpers';
import { expect, loginAsAdmin, openClientsSubtab, openTab, test } from './helpers';

test.afterEach(async ({ request }) => removeTestData(request));

const editor = (page: Page) => page.locator('#autoinstall-editor-modal');
const raw = (page: Page) => editor(page).getByLabel('Content');
const tab = (page: Page, name: string) => editor(page).getByRole('tab', { name, exact: true });

async function debianImage(page: Page) {
  const suffix = testSuffix();
  const image = `debian-13-netinst-${suffix}.iso`;
  await uploadImage(page, image);
  await api(page, 'PUT', `images?filename=${encodeURIComponent(image)}`, { distro: 'debian' });
  return { suffix, image };
}

async function fillAccount(page: Page, scope: string) {
  const account = page.locator(scope).getByRole('group', { name: 'Account 1' });
  await account.getByLabel('Username').fill('ops');
  await account.getByLabel('Password', { exact: true }).fill('correct horse');
}

test('settings and hand edits live in one file', async ({ page }) => {
  await loginAsAdmin(page);
  const { suffix, image } = await debianImage(page);
  await openTab(page, 'autoinstall');
  await page.getByRole('button', { name: 'New File' }).click();
  await expect(tab(page, 'Settings')).toHaveAttribute('aria-selected', 'true');
  await tab(page, 'Settings').focus();
  await page.keyboard.press('ArrowRight');
  await expect(tab(page, 'Raw')).toBeFocused();
  await expect(raw(page)).toBeVisible();
  await tab(page, 'Settings').click();
  await editor(page).getByLabel('Image this file is for').selectOption(image);
  await fillAccount(page, '#autoinstall-editor-modal');
  await editor(page).getByLabel('Filename').fill(`web-${suffix}`);
  await tab(page, 'Raw').click();
  await expect(raw(page)).toHaveValue(/d-i passwd\/root-login/);
  await expect(editor(page).getByText('This file holds password hashes.')).toBeVisible();
  await expect(editor(page).getByLabel('Filename')).toHaveValue(`web-${suffix}.cfg`);
  expect(await raw(page).inputValue()).not.toContain('correct horse');
  await settle(page);
  expect(await scan(page, { include: '#autoinstall-editor-modal' })).toEqual([]);

  await raw(page).fill((await raw(page).inputValue()).replace('select full-upgrade', 'select none'));
  await tab(page, 'Settings').click();
  await expect(editor(page).getByText('This file also has changes made by hand')).toBeVisible();
  await settle(page);
  expect(await scan(page, { include: '#autoinstall-editor-modal' })).toEqual([]);
  await editor(page).getByLabel('Extra packages').fill('htop');
  await editor(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(editor(page)).toBeHidden();

  const row = page.locator('#autoinstall-table tr', { hasText: `web-${suffix}.cfg` });
  await expect(row).toContainText('Password hashes');
  await row.getByRole('button', { name: `web-${suffix}.cfg` }).click();
  await expect(editor(page).getByLabel('Extra packages')).toHaveValue('htop');
  await expect(editor(page).getByRole('group', { name: 'Account 1' }).getByText('Saved. Leave empty to keep it.')).toBeVisible();
  await tab(page, 'Raw').click();
  const content = await raw(page).inputValue();
  expect(content).toContain('select none');
  expect(content).toContain("apt-get install -y 'htop'");
  expect(content).toContain('$6$');
});

test('a line changed in both places is a choice', async ({ page }) => {
  await loginAsAdmin(page);
  const { image } = await debianImage(page);
  await openTab(page, 'autoinstall');
  for (const [button, zone] of [['Keep my edits', 'Etc/UTC'], ['Use the settings', 'Europe/Paris']]) {
    await page.getByRole('button', { name: 'New File' }).click();
    await editor(page).getByLabel('Image this file is for').selectOption(image);
    await editor(page).getByLabel('Time zone').fill('Europe/London');
    await fillAccount(page, '#autoinstall-editor-modal');
    await tab(page, 'Raw').click();
    await expect(raw(page)).toHaveValue(/time\/zone string Europe\/London/);
    await raw(page).fill((await raw(page).inputValue()).replace('time/zone string Europe/London', 'time/zone string Etc/UTC'));
    await tab(page, 'Settings').click();
    await editor(page).getByLabel('Time zone').fill('Europe/Paris');
    await tab(page, 'Raw').click();
    await expect(editor(page).getByRole('group', { name: 'You and the settings changed the same lines' })).toBeFocused();
    await editor(page).getByRole('button', { name: button }).click();
    await expect(editor(page).locator('#answer-conflicts')).toBeHidden();
    expect(await raw(page).inputValue()).toContain(`time/zone string ${zone}\n`);
    page.once('dialog', dialog => dialog.accept());
    await editor(page).getByRole('button', { name: 'Cancel' }).click();
    await expect(editor(page)).toBeHidden();
  }
});

test('an uploaded file opens as a file', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `own-${testSuffix()}.cfg`;
  await api(page, 'POST', 'autoinstall-files/save', { distro: 'debian', filename: name, content: 'd-i mine string yes\n' });
  await openTab(page, 'autoinstall');
  await page.getByRole('button', { name }).click();
  await expect(raw(page)).toHaveValue('d-i mine string yes\n');
  await tab(page, 'Settings').click();
  await expect(editor(page).getByText('This file was uploaded or written by hand')).toBeVisible();
  await expect(editor(page).getByLabel('Image this file is for')).toBeHidden();
  await tab(page, 'Raw').click();
  await raw(page).fill('d-i mine string no\n');
  await editor(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(editor(page)).toBeHidden();
  expect((await api(page, 'GET', `autoinstall-files/get?distro=debian&filename=${name}`)).content).toBe('d-i mine string no\n');
});

test('a profile can move from settings to a complete file', async ({ page }) => {
  await loginAsAdmin(page);
  const { suffix, image } = await debianImage(page);
  await openClientsSubtab(page, 'deployment-profiles');
  await page.getByRole('button', { name: 'Add Deployment Profile' }).click();
  const profile = page.locator('#deployment-profile-modal');
  await profile.getByLabel('Name *').fill(`Web ${suffix}`);
  await profile.getByLabel('Image', { exact: true }).selectOption(image);
  await profile.getByLabel('Fill in the settings here').check();
  await fillAccount(page, '#deployment-profile-modal');
  await profile.getByRole('button', { name: 'Edit the complete file' }).click();
  await expect(raw(page)).toHaveValue(/add_account 'ops'/);
  await editor(page).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(editor(page)).toBeHidden();
  await expect(profile.getByLabel('Auto-install file', { exact: true })).toHaveValue(`debian/web-${suffix}.cfg`);
  await profile.getByLabel('Fill in the settings here').check();
  await expect(profile.getByLabel('Username')).toHaveValue('ops');
  await profile.locator('#dp-method-file').check();
  await profile.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(profile).toBeHidden();
  const saved = (await api(page, 'GET', 'deployment-profiles')).find((item: any) => item.name === `Web ${suffix}`);
  expect(saved).toMatchObject({ auto_install_file: `debian/web-${suffix}.cfg` });
  expect(saved.setup).toBeFalsy();
});
