import { randomBytes } from 'node:crypto';
import type { Page } from '@playwright/test';
import { scan, setTheme, settle, themes } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, test } from './helpers';

test.use({ ignoreHTTPSErrors: true, viewport: { width: 1600, height: 1000 } });
test.describe.configure({ mode: 'serial' });

async function api(page: Page, method: string, path: string, body?: unknown) {
  return page.evaluate(async ({ method, path, body }) => {
    const response = await (window as any).authFetch('/api/' + path, {
      method, headers: { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const result = await response.json();
    if (!result.success) throw new Error(result.error);
    return result.data;
  }, { method, path, body });
}

async function addImage(page: Page, filename: string, name: string) {
  await page.evaluate(async filename => {
    const form = new FormData();
    form.append('file', new Blob([new Uint8Array(4096)]), filename);
    form.append('public', 'true');
    await (window as any).authFetch('/api/images/upload', { method: 'POST', body: form });
  }, filename);
  await api(page, 'PUT', `images?filename=${encodeURIComponent(filename)}`, { public: true, enabled: true, name });
}

async function restore(page: Page) {
  const layout = await api(page, 'GET', 'boot-menu/layout');
  await api(page, 'PUT', 'boot-menu/layout', { menus: layout.menus.map((menu: any) => ({ id: menu.id, entries: null })) });
}

async function fixtures(page: Page) {
  const suffix = randomBytes(5).toString('hex');
  const names = [`Alpha ${suffix}`, `Beta $& ${suffix}`];
  const files = [`alpha-${suffix}.iso`, `beta-${suffix}.iso`];
  await addImage(page, files[0], names[0]);
  await addImage(page, files[1], names[1]);
  return {
    suffix, names, files,
    cleanup: async () => {
      for (const file of files) await api(page, 'DELETE', `images?filename=${encodeURIComponent(file)}&delete_file=true`);
      for (const group of await api(page, 'GET', 'groups')) if (group.name.includes(suffix)) await api(page, 'DELETE', `groups/delete?id=${group.id}`);
      await restore(page);
    },
  };
}

const editor = (page: Page) => page.locator('#boot-menu-layout');
const menuList = (page: Page, name: string) => editor(page).getByRole('list', { name: `Entries in ${name}`, exact: true });
const entry = (page: Page, menu: string, name: string) => menuList(page, menu).locator(':scope > li').filter({ has: page.locator(':scope > .menu-entry-row .menu-entry-name').getByText(name, { exact: true }) });
const names = (page: Page, menu: string) => menuList(page, menu).locator(':scope > li > .menu-entry-row .menu-entry-name').allTextContents();
const stored = async (page: Page, name: string) => (await api(page, 'GET', 'boot-menu/layout')).menus.find((menu: any) => menu.name === name).entries.map((entry: any) => entry.label || entry.key);

async function createSubmenu(page: Page, name: string, parent = 'Main menu') {
  await editor(page).getByRole('button', { name: 'New submenu' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'New submenu' });
  await expect(dialog.getByLabel('Name')).toBeFocused();
  await page.keyboard.type(name);
  await dialog.getByLabel('Description').fill('For the workshop');
  await dialog.getByLabel('Inside').selectOption({ label: await dialog.getByLabel('Inside').locator('option').filter({ hasText: parent }).textContent() || '' });
  await dialog.getByLabel('Name').press('Enter');
  await expect(dialog).toBeHidden();
  await expect(editor(page).getByRole('status')).toHaveText(`Submenu ${name} created.`);
}

test('submenus are created, filled, ordered and deleted with the keyboard alone', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await openTab(page, 'boot-menu');
  const [alpha, beta] = data.names;
  const outer = `Workshop ${data.suffix}`;
  const inner = `Laptops ${data.suffix}`;
  const status = editor(page).getByRole('status');
  const emulator = page.locator('#boot-menu-emulator');

  await createSubmenu(page, outer);
  await expect(entry(page, 'Main menu', outer)).toContainText('Hidden while empty');
  await createSubmenu(page, inner, outer);

  for (const name of [alpha, beta]) {
    await entry(page, 'Main menu', name).getByRole('button', { name: `Move ${name} to another menu` }).press('Enter');
    const target = editor(page).getByLabel('Move to');
    await expect(target).toBeFocused();
    await target.selectOption({ label: await target.locator('option').filter({ hasText: outer }).textContent() || '' });
    await target.press('Tab');
    await page.keyboard.press('Enter');
    await expect(status).toContainText(`${name} moved to ${outer}`);
    await expect(entry(page, outer, name).getByRole('button', { name: `Move ${name} to another menu` })).toBeFocused();
  }
  expect(await names(page, 'Main menu')).not.toContain(alpha);

  const position = (await names(page, outer)).indexOf(beta);
  await entry(page, outer, beta).getByRole('button', { name: `Move ${beta} up` }).focus();
  for (let index = position; index > 0; index--) {
    await page.keyboard.press('Enter');
    await expect(status).toContainText(`${beta} is now ${index} of`);
    await expect(entry(page, outer, beta).getByRole('button', { name: `Move ${beta} up` })).toBeFocused();
  }
  await page.keyboard.press('Enter');
  await expect(status).toHaveText(`${beta} is already first.`);
  await expect.poll(async () => (await stored(page, outer))[0]).toBe(beta);

  await emulator.getByRole('option', { name: outer }).click();
  await expect(emulator.getByRole('listbox').getByRole('option').first()).toContainText(beta);
  await expect(emulator.getByRole('option', { name: alpha })).toBeVisible();

  await entry(page, outer, beta).getByRole('button', { name: `Move ${beta} to another menu` }).press('Enter');
  await editor(page).getByLabel('Move to').selectOption({ label: 'Main menu' });
  await editor(page).getByRole('button', { name: 'Move', exact: true }).press('Enter');
  await expect(status).toContainText(`${beta} moved to Main menu`);
  await expect(entry(page, 'Main menu', beta)).toBeVisible();
  await expect(emulator.getByRole('option', { name: beta })).toBeVisible();

  await entry(page, 'Main menu', outer).getByRole('button', { name: `Edit ${outer}` }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Edit submenu' });
  await expect(dialog.getByLabel('Description')).toHaveValue('For the workshop');
  await expect(dialog.getByLabel('Inside').locator('option').filter({ hasText: inner })).toHaveCount(0);
  await dialog.getByLabel('Name').fill('');
  await dialog.getByLabel('Name').press('Enter');
  await expect(dialog.getByLabel('Name')).toHaveAccessibleDescription('Enter a name for the submenu.');
  await dialog.getByLabel('Name').fill(`Renamed ${data.suffix}`);
  await dialog.getByLabel('Name').press('Enter');
  await expect(entry(page, 'Main menu', `Renamed ${data.suffix}`)).toBeVisible();
  await expect(emulator.getByRole('option', { name: `Renamed ${data.suffix}` })).toBeVisible();

  await entry(page, 'Main menu', `Renamed ${data.suffix}`).getByRole('button', { name: `Edit Renamed ${data.suffix}` }).press('Enter');
  await dialog.getByRole('button', { name: 'Delete submenu' }).press('Enter');
  await expect(status).toContainText('Its contents are in the main menu.');
  expect(await names(page, 'Main menu')).toEqual(expect.arrayContaining([alpha, beta, inner]));
  await expect(emulator.getByRole('option', { name: alpha })).toBeVisible();
  await data.cleanup();
});

test('entries are dragged into order and into submenus', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  const [alpha, beta] = data.names;
  const submenu = `Drop here ${data.suffix}`;
  await api(page, 'POST', 'groups', { name: submenu, enabled: true });
  await page.route('**/api/boot-menu/layout', async (route) => {
    const response = await route.fetch();
    if (route.request().method() === 'PUT') await new Promise(resolve => setTimeout(resolve, 120));
    await route.fulfill({ response });
  });
  await openTab(page, 'boot-menu');
  const grip = (menu: string, name: string) => entry(page, menu, name).locator(':scope > .menu-entry-row .menu-grip');
  const row = (menu: string, name: string) => entry(page, menu, name).locator(':scope > .menu-entry-row');

  const refreshed = page.waitForResponse('**/api/clients/menu-preview*');
  await grip('Main menu', beta).dragTo(row('Main menu', alpha), { targetPosition: { x: 60, y: 3 } });
  await expect.poll(async () => (await names(page, 'Main menu')).filter(name => data.names.includes(name))).toEqual([beta, alpha]);
  await refreshed;

  await grip('Main menu', alpha).dragTo(row('Main menu', submenu));
  await expect(entry(page, submenu, alpha)).toBeVisible();
  await expect.poll(async () => await stored(page, submenu)).toContain(alpha);
  await expect(editor(page).getByRole('status')).toContainText(`${alpha} moved to ${submenu}`);
  await page.unrouteAll({ behavior: 'wait' });
  await data.cleanup();
});

test('headings and built-in entries can be added, changed and removed', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await openTab(page, 'boot-menu');
  const status = editor(page).getByRole('status');
  const emulator = page.locator('#boot-menu-emulator');
  await editor(page).getByRole('button', { name: 'Add entry to Main menu' }).click();
  await editor(page).getByLabel('Heading text').fill('Pick one');
  await editor(page).getByLabel('Heading text').press('Enter');
  await expect(status).toHaveText('Pick one added to Main menu.');
  await expect(emulator.locator('.emulator-screen')).toContainText('Pick one');

  await entry(page, 'Main menu', 'Pick one').getByRole('button', { name: 'Edit Pick one' }).click();
  await editor(page).getByLabel('Heading text').fill('Discarded');
  await page.keyboard.press('Escape');
  await expect(entry(page, 'Main menu', 'Pick one').getByRole('button', { name: 'Edit Pick one' })).toBeFocused();

  await entry(page, 'Main menu', 'Reboot').getByRole('button', { name: 'Remove Reboot' }).click();
  await expect(status).toHaveText('Reboot removed from Main menu.');
  await expect(emulator.getByRole('option', { name: 'Reboot' })).toHaveCount(0);
  await expect(entry(page, 'Main menu', 'Boot from Local Disk').getByRole('button', { name: /^Remove/ })).toHaveCount(0);

  await editor(page).getByRole('button', { name: 'Restore automatic order' }).click();
  await expect(status).toHaveText('Automatic order restored.');
  await expect(emulator.getByRole('option', { name: 'Reboot' })).toBeVisible();
  expect(await names(page, 'Main menu')).not.toContain('Pick one');
  await expect(editor(page).getByRole('button', { name: 'Restore automatic order' })).toBeHidden();
  await data.cleanup();
});

test('a change made elsewhere is not overwritten', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await openTab(page, 'boot-menu');
  await expect(entry(page, 'Main menu', data.names[0])).toBeVisible();
  await api(page, 'PUT', 'boot-menu/layout', { menus: [{ id: 0, entries: ['shell', 'local'] }] });
  await entry(page, 'Main menu', data.names[1]).getByRole('button', { name: `Move ${data.names[1]} up` }).click();
  await expect(editor(page).getByRole('status')).toContainText('has changed since it was loaded');
  await expect.poll(async () => (await names(page, 'Main menu')).indexOf('Drop to iPXE shell')).toBeLessThan((await names(page, 'Main menu')).indexOf('Boot from Local Disk'));
  await data.cleanup();
});

test('viewers see the arrangement without controls', async ({ page }) => {
  await loginAsViewer(page);
  await openTab(page, 'boot-menu');
  await expect(entry(page, 'Main menu', 'Boot from Local Disk')).toBeVisible();
  await expect(editor(page).getByRole('button', { name: /Move|Add|Remove|New submenu|Restore/ })).toHaveCount(0);
});

test('submenu controls are large enough and fit a narrow screen', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await api(page, 'POST', 'groups', { name: `A submenu with a rather long name ${data.suffix}`, enabled: true });
  await page.setViewportSize({ width: 320, height: 800 });
  await page.evaluate(() => document.querySelector<HTMLElement>('.sidebar-nav .nav-item[data-tab="boot-menu"]')!.click());
  await editor(page).getByRole('button', { name: 'Add entry to Main menu' }).click();
  await expect(editor(page).getByLabel('Entry', { exact: true })).toBeFocused();
  const problems = await editor(page).evaluate(section => {
    const visible = [...section.querySelectorAll<HTMLElement>('*')].filter(element => element.offsetParent);
    return [
      ...visible.filter(element => element.getBoundingClientRect().right > section.getBoundingClientRect().right + 1).map(element => `wide ${element.className}`),
      ...visible.filter(element => element.matches('button, select, input') && (element.offsetWidth < 24 || element.offsetHeight < 24)).map(element => `small ${element.className}`),
    ];
  });
  expect(problems).toEqual([]);
  await data.cleanup();
});

test('the arrangement and the submenu dialog have no WCAG A or AA violations', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await openTab(page, 'boot-menu');
  await createSubmenu(page, `Workshop ${data.suffix}`);
  for (const theme of themes) {
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page), theme).toEqual([]);
    await editor(page).getByRole('button', { name: 'New submenu' }).click();
    await expect(page.getByRole('dialog', { name: 'New submenu' })).toBeVisible();
    await settle(page);
    expect(await scan(page), `${theme} dialog`).toEqual([]);
    await page.keyboard.press('Escape');
    await expect(editor(page).getByRole('button', { name: 'New submenu' })).toBeFocused();
  }
  await data.cleanup();
});
