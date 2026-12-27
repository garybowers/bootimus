import type { Page } from '@playwright/test';
import { createClientViaUI, expect, loginAsAdmin, loginAsViewer, openTab, randomMAC, test } from './helpers';
import { adminTabs, api, removeTestData, scan, setTheme, settle, testSuffix, themes, uploadImage } from './accessibility-helpers';

test.afterEach(({ request }) => removeTestData(request));

async function addClient(page: Page, extra: Record<string, unknown> = {}) {
  const mac = randomMAC();
  const name = `keys-${testSuffix()}`;
  await api(page, 'POST', 'clients', { mac_address: mac, name, enabled: true });
  if (Object.keys(extra).length) await api(page, 'PUT', `clients?mac=${encodeURIComponent(mac)}`, extra);
  await page.evaluate(() => (window as any).loadClients());
  return { mac, name };
}

const focusInside = (page: Page, selector: string) =>
  page.evaluate((selector) => !!document.activeElement?.closest(selector), selector);

test('the skip link and the navigation work with the keyboard', async ({ page }) => {
  await loginAsAdmin(page);
  await page.reload();
  await expect(page.locator('#main-app')).toBeVisible();
  await expect(page).toHaveTitle(/^Server Info/);
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Skip to main content' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('#main-content')).toBeFocused();

  const images = page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Images', exact: true });
  await images.focus();
  await page.keyboard.press('Enter');
  await expect(images).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('[aria-current="page"]')).toHaveCount(1);
  await expect(page.getByRole('heading', { name: 'Image Management' })).toBeFocused();
  await expect(page).toHaveTitle(/^Images/);
  await expect(page.locator('h1:visible')).toHaveCount(1);
});

test('a dialog takes, keeps and returns the focus', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clients');
  const opener = page.locator('#clients-tab').getByRole('button', { name: 'Add Client', exact: true });
  await opener.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Add Client' });
  await expect(dialog).toBeVisible();
  await expect(page.locator('#add-client-modal').getByLabel('MAC Address *')).toBeFocused();
  await expect(page.locator('#main-app')).toHaveJSProperty('inert', true);
  const seen = new Set<string>();
  for (let i = 0; i < 20; i++) {
    await page.keyboard.press('Tab');
    expect(await focusInside(page, '#add-client-modal')).toBe(true);
    seen.add(await page.evaluate(() => document.activeElement!.outerHTML.slice(0, 80)));
  }
  expect(seen.size).toBeGreaterThan(4);
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press('Shift+Tab');
    expect(await focusInside(page, '#add-client-modal')).toBe(true);
  }
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(opener).toBeFocused();
  await expect(page.locator('#main-app')).toHaveJSProperty('inert', false);
});

test('Escape asks before it throws away typed text', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clients');
  await page.locator('#clients-tab').getByRole('button', { name: 'Add Client', exact: true }).click();
  await page.locator('#add-client-modal').getByLabel('MAC Address *').fill('02:00');
  page.removeAllListeners('dialog');
  const questions: string[] = [];
  let answer = false;
  page.on('dialog', (dialog) => {
    questions.push(dialog.message());
    return answer ? dialog.accept() : dialog.dismiss();
  });
  await page.keyboard.press('Escape');
  expect(questions).toEqual(['Discard your unsaved changes?']);
  await expect(page.locator('#add-client-modal').getByLabel('MAC Address *')).toHaveValue('02:00');
  await expect(page.locator('#add-client-modal').getByLabel('MAC Address *')).toBeFocused();
  answer = true;
  await page.keyboard.press('Escape');
  await expect(page.locator('#add-client-modal')).toBeHidden();
});

test('a client can be opened, edited and left with the keyboard alone', async ({ page }) => {
  await loginAsAdmin(page);
  const { mac, name } = await addClient(page);
  await openTab(page, 'clients');
  await page.locator('#clients-table').getByRole('button', { name: mac }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name, level: 2 })).toBeFocused();
  await expect(page).toHaveTitle(new RegExp(`^${name}`));
  const edit = page.locator('#client-detail-actions').getByRole('button', { name: 'Edit' });
  await edit.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog', { name: 'Edit Client' })).toBeVisible();
  await expect(page.locator('#edit-client-name')).toBeFocused();
  await page.keyboard.press('End');
  await page.keyboard.type('-new');
  await page.keyboard.press('Enter');
  await expect(page.locator('#edit-client-modal')).toBeHidden();
  await expect(page.getByRole('heading', { name: `${name}-new`, level: 2 })).toBeVisible();
  await expect(edit).toBeFocused();
});

test('refreshing a table keeps the focus', async ({ page }) => {
  await loginAsAdmin(page);
  const { mac } = await addClient(page);
  await openTab(page, 'clients');
  const button = page.locator('#clients-table tr', { hasText: mac }).getByRole('button', { name: 'Next Boot' });
  await button.focus();
  await page.evaluate(() => {
    document.activeElement!.setAttribute('data-stale', '');
    return (window as any).loadClients();
  });
  await expect(page.locator('[data-stale]')).toHaveCount(0);
  await expect(button).toBeFocused();
  await expect(button).toHaveAccessibleDescription(mac);
});

test('tables can be sorted, grouped and filtered with the keyboard', async ({ page }) => {
  await loginAsAdmin(page);
  const name = `sort-${testSuffix()}`;
  await uploadImage(page, `${name}.iso`);
  await openTab(page, 'images');
  await page.evaluate(() => (window as any).loadImages());
  const header = page.getByRole('columnheader', { name: 'Size' });
  await header.getByRole('button').focus();
  await page.keyboard.press('Enter');
  await expect(header).toHaveAttribute('aria-sort', 'ascending');
  await expect(header.getByRole('button')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(header).toHaveAttribute('aria-sort', 'descending');
  await expect(page.getByRole('checkbox', { name: `Select ${name}` })).toBeVisible();
  await expect(page.getByRole('table', { name: 'Image Management' })).toBeVisible();

  await page.locator('#images-group-toggle').click();
  const group = page.locator('#images-table').getByRole('button', { name: /^Ungrouped/ });
  await expect(group).toHaveAttribute('aria-expanded', 'true');
  await group.focus();
  await page.keyboard.press('Enter');
  await expect(group).toHaveAttribute('aria-expanded', 'false');
  await expect(group).toBeFocused();
  await page.keyboard.press('Enter');
  await page.locator('#images-group-toggle').click();

  await page.locator('#images-tab').getByRole('searchbox', { name: 'Filter this list' }).fill(name);
  await expect(page.locator('#live-polite')).toContainText('Results: 1');
});

test('subtabs follow the tab pattern', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clients');
  const list = page.getByRole('tablist', { name: 'Clients' });
  await list.getByRole('tab', { name: 'Clients', exact: true }).focus();
  await page.keyboard.press('ArrowRight');
  const groups = list.getByRole('tab', { name: 'Client Groups' });
  await expect(groups).toBeFocused();
  await expect(groups).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('tabpanel', { name: 'Client Groups' })).toBeVisible();
  await page.keyboard.press('End');
  await expect(list.getByRole('tab', { name: 'Enrolment Rules' })).toHaveAttribute('aria-selected', 'true');
  await expect(list.locator('[tabindex="0"]')).toHaveCount(1);
});

test('notifications are announced and stay long enough to read', async ({ page }) => {
  await loginAsAdmin(page);
  await page.clock.install();
  await page.evaluate(() => {
    (window as any).showAlert('Something broke', 'error');
    (window as any).showNotification('All saved', 'success');
  });
  await page.clock.runFor(100);
  await expect(page.locator('#live-assertive')).toContainText('Something broke');
  await expect(page.locator('#live-polite')).toContainText('All saved');
  await page.clock.runFor(7_000);
  await expect(page.locator('.notification', { hasText: 'All saved' })).toBeVisible();
  await page.clock.runFor(60_000);
  await expect(page.locator('.notification', { hasText: 'All saved' })).toHaveCount(0);
  const error = page.locator('.notification', { hasText: 'Something broke' });
  await expect(error).toBeVisible();
  await error.getByRole('button', { name: 'Dismiss notification' }).press('Enter');
  await expect(error).toHaveCount(0);
});

test('a failed login is announced and tied to the fields', async ({ page }) => {
  await page.goto('/');
  await expect(page).toHaveTitle(/^Sign In/);
  const password = page.locator('#login-form').getByLabel('Password');
  await page.locator('#login-form').getByLabel('Username').fill('nobody');
  await password.fill('wrong');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert')).toContainText(/\S/);
  await expect(password).toBeFocused();
  await expect(password).toHaveAttribute('aria-invalid', 'true');
  await expect(password).toHaveAccessibleDescription(/\S/);
});

test('an expired session keeps the open dialog and what was typed', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clients');
  await page.locator('#clients-tab').getByRole('button', { name: 'Add Client', exact: true }).click();
  await page.locator('#add-client-modal').getByLabel('Name', { exact: true }).fill('Half typed');
  await page.evaluate(() => (window as any).showLoginScreen());
  await expect(page.locator('#login-username')).toBeFocused();
  await expect(page.locator('#login-screen')).toHaveJSProperty('inert', false);
  await expect(page.locator('#add-client-modal')).toHaveJSProperty('inert', true);
  await page.evaluate(() => (window as any).showApp());
  await expect(page.locator('#add-client-name')).toHaveValue('Half typed');
  expect(await focusInside(page, '#add-client-modal')).toBe(true);
});

test('the serial console keeps Tab and Escape and has a way out', async ({ page }) => {
  const received: string[] = [];
  let closed = false;
  await page.routeWebSocket(/clients\/console/, (socket) => {
    socket.onMessage((message) => { received.push(typeof message === 'string' ? message : message.toString('latin1')); });
    socket.onClose(() => { closed = true; });
  });
  await loginAsAdmin(page);
  const { mac } = await addClient(page, { ipmi_host: '127.0.0.1' });
  await openTab(page, 'clients');
  const opener = page.locator('#clients-table tr', { hasText: mac }).getByRole('button', { name: 'Console' });
  await opener.click();
  const dialog = page.getByRole('dialog', { name: /Remote Console/ });
  await expect(dialog.getByRole('textbox', { name: 'Serial console' })).toBeFocused();
  await expect(dialog).toHaveAccessibleDescription(/Ctrl\+Shift\+Enter/);
  await expect.poll(() => received.some(message => message.includes('resize'))).toBe(true);
  await page.keyboard.press('Tab');
  await page.keyboard.press('Escape');
  await expect.poll(() => received.join('')).toContain('\t\x1b');
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Control+Shift+Enter');
  await expect(dialog.getByRole('button', { name: 'Disconnect' })).toBeFocused();
  for (const theme of themes) {
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page), theme).toEqual([]);
  }
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect.poll(() => closed).toBe(true);
  await expect(opener).toBeFocused();
});

test('an image file can be chosen without a mouse', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'images');
  await page.locator('#images-tab').getByRole('button', { name: 'Upload ISO' }).click();
  await expect(page.getByRole('dialog', { name: /Upload/ })).toBeVisible();
  await page.locator('#file-input').focus();
  await expect(page.locator('#file-input')).toBeFocused();
  const chooser = page.waitForEvent('filechooser');
  await page.keyboard.press('Space');
  await (await chooser).setFiles({ name: 'keyboard.iso', mimeType: 'application/octet-stream', buffer: Buffer.alloc(16) });
  await expect(page.locator('#file-input')).toHaveAccessibleDescription(/keyboard\.iso/);
});

test('automatic updates can be paused from the account menu', async ({ page }) => {
  await loginAsAdmin(page);
  const menu = page.getByRole('button', { name: 'Account menu' });
  await menu.press('Enter');
  await expect(menu).toHaveAttribute('aria-expanded', 'true');
  const pause = page.getByRole('button', { name: 'Pause automatic updates' });
  await pause.press('Enter');
  await expect(pause).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await expect(menu).toBeFocused();
  await expect(menu).toHaveAttribute('aria-expanded', 'false');
  let requests = 0;
  page.on('request', (request) => { if (request.url().includes('/api/')) requests++; });
  await page.waitForTimeout(6_500);
  expect(requests).toBe(0);
});

test('an error on screen does not cover the title bar or the menu button', async ({ page }) => {
  await loginAsAdmin(page);
  await page.evaluate(() => (window as unknown as { showAlert: (text: string, type: string) => void }).showAlert('Something went wrong', 'error'));
  await expect(page.locator('.notification.show')).toBeVisible();
  await page.locator('.user-profile-button').click();
  await expect(page.locator('#user-profile-dropdown')).toHaveClass(/show/);
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.locator('#nav-toggle').click();
  await expect(page.locator('.sidebar-nav')).toBeVisible();
  await expect(page.locator('.notification.show')).toBeVisible();
});

test('every page can be reached and fits on a 320 pixel wide screen', async ({ page }) => {
  await loginAsAdmin(page);
  await createClientViaUI(page, randomMAC(), `narrow-${testSuffix()}`);
  await page.setViewportSize({ width: 320, height: 256 });
  const toggle = page.getByRole('button', { name: 'Menu', exact: true });
  const nav = page.getByRole('navigation', { name: 'Main' });
  await expect(nav).toBeHidden();
  const tooWide: Record<string, number> = {};
  for (const tab of adminTabs) {
    await toggle.press('Enter');
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const item = nav.locator(`[data-tab="${tab}"]`);
    await item.press('Enter');
    await expect(nav).toBeHidden();
    await expect(page.locator(`#${tab}-tab`)).toBeVisible();
    await settle(page);
    const width = await page.evaluate(() => document.documentElement.scrollWidth);
    if (width > 320) tooWide[tab] = width;
  }
  expect(tooWide).toEqual({});
  await toggle.press('Enter');
  await page.keyboard.press('Escape');
  await expect(nav).toBeHidden();
  await expect(toggle).toBeFocused();
});

test('controls hidden from read-only users stay hidden from screen readers', async ({ page }) => {
  await loginAsViewer(page);
  const nav = page.getByRole('navigation', { name: 'Main' });
  await expect(nav.getByRole('button', { name: 'Images', exact: true })).toBeVisible();
  await expect(nav.getByRole('button', { name: 'Users', exact: true })).toHaveCount(0);
  await openTab(page, 'clients');
  await expect(page.locator('#clients-tab').getByRole('button', { name: 'Add Client', exact: true })).toHaveCount(0);
});

test('the language change reaches the hidden labels and every language is complete', async ({ page }) => {
  await loginAsAdmin(page);
  await page.locator('#lang-select').selectOption('de');
  await expect(page.locator('html')).toHaveAttribute('lang', 'de');
  await expect(page.locator('.skip-link')).toHaveText('Zum Hauptinhalt springen');
  await expect(page.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();
  const missing = await page.evaluate(`Object.entries(TRANSLATIONS).flatMap(([lang, words]) =>
    Object.keys(TRANSLATIONS['en-GB']).filter(key => !words[key] && !key.startsWith('drivers.')).map(key => lang + ' ' + key))`);
  expect(missing).toEqual([]);
});
