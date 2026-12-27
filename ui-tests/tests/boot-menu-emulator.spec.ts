import { randomBytes } from 'node:crypto';
import type { Locator, Page } from '@playwright/test';
import { expect, loginAsAdmin, loginAsViewer, openTab, test } from './helpers';

test.use({ ignoreHTTPSErrors: true, viewport: { width: 1600, height: 1000 } });

const hostileName = `Evil <img src=x onerror=window.__xss=1> "quoted" ')`;
const bootEndpoints = /\/(boot-auth|boot-menu-image|menu\.ipxe|boot-event|isos?|boot|tools|autoexec\.ipxe)(\/|\?|$)/;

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

async function addImage(page: Page, filename: string, changes: Record<string, unknown>) {
  await page.evaluate(async filename => {
    const form = new FormData();
    form.append('file', new Blob([new Uint8Array(4096)]), filename);
    form.append('public', 'true');
    const response = await (window as any).authFetch('/api/images/upload', { method: 'POST', body: form });
    const result = await response.json();
    if (!result.success) throw new Error(result.error);
  }, filename);
  return api(page, 'PUT', `images?filename=${encodeURIComponent(filename)}`, { public: true, enabled: true, ...changes });
}

async function fixtures(page: Page) {
  const suffix = randomBytes(6).toString('hex');
  const mac = ['02', ...randomBytes(5).toString('hex').match(/../g)!].join(':');
  const group = await api(page, 'POST', 'groups', { name: `Rescue ${suffix}`, enabled: true });
  const files = { plain: `plain-${suffix}.iso`, grouped: `grouped-${suffix}.iso`, hostile: `hostile-${suffix}.iso` };
  await addImage(page, files.plain, { name: `Plain ${suffix}` });
  await addImage(page, files.grouped, { name: `Grouped ${suffix}`, group_id: group.id });
  await addImage(page, files.hostile, { name: hostileName });
  await api(page, 'POST', 'clients', { mac_address: mac, name: `emulated-${suffix}`, enabled: true, show_public_images: true });
  return {
    suffix, mac, files,
    cleanup: async () => {
      for (const file of Object.values(files)) await api(page, 'DELETE', `images?filename=${encodeURIComponent(file)}`);
      await api(page, 'DELETE', `clients?mac=${encodeURIComponent(mac)}`);
      await api(page, 'DELETE', `groups/delete?id=${group.id}`);
    },
  };
}

async function openEmulator(page: Page, mac: string) {
  await openTab(page, 'boot-menu');
  await page.fill('#menu-preview-mac', mac);
  await page.locator('#menu-preview-mac').press('Enter');
  const emulator = page.locator('#boot-menu-emulator');
  await expect(emulator.locator('.emulator-surface')).toBeVisible();
  return emulator;
}

function option(emulator: Locator, name: string | RegExp) {
  return emulator.getByRole('option', { name });
}

async function runScript(page: Page, script: string) {
  await page.evaluate(script => {
    document.getElementById('script-emulator')?.remove();
    const container = document.createElement('div');
    container.id = 'script-emulator';
    container.style.cssText = 'position: fixed; inset: 0; z-index: 9999; overflow: auto; background: white';
    document.body.append(container);
    const run = document.createElement('script');
    run.textContent = `window.scriptEmulator = new BootMenuEmulator(document.getElementById('script-emulator')); window.scriptEmulator.load({ script: ${JSON.stringify(script).replace(/</g, '\\u003c')}, mac: '02:00:00:00:00:01' });`;
    document.body.append(run);
    run.remove();
  }, script);
  return page.locator('#script-emulator');
}

test('the emulator runs the real menu with the keyboard and mouse and changes nothing', async ({ page }) => {
  await loginAsAdmin(page);
  const data = await fixtures(page);
  await api(page, 'POST', 'clients/next-boot', { mac_address: data.mac, image_filename: data.files.plain });
  const client = async () => (await api(page, 'GET', 'clients')).find((entry: any) => entry.mac_address === data.mac);
  const state = async () => ({ client: await client(), logs: await api(page, 'GET', 'logs') });
  const pending = await state();
  expect(pending.client.next_boot_image).toBe(data.files.plain);
  const requests: string[] = [];
  page.on('request', request => requests.push(request.url()));

  const emulator = await openEmulator(page, data.mac);
  const outcome = emulator.getByRole('region', { name: 'Result' });
  await expect(outcome).toContainText(data.files.plain);
  await expect(emulator.locator('.emulator-notes')).toContainText('nothing is logged');
  expect(await state()).toEqual(pending);
  await outcome.getByRole('button', { name: 'Carry on as if it failed' }).click();
  await expect(option(emulator, `Plain ${data.suffix}`)).toHaveAttribute('aria-selected', 'true', { timeout: 15000 });

  await api(page, 'POST', 'clients/next-boot', { mac_address: data.mac, image_filename: '' });
  const before = await state();
  await page.locator('#menu-preview-mac').press('Enter');
  const menu = emulator.getByRole('listbox');
  await expect(emulator.getByText('The countdown is held at')).toBeVisible();
  await menu.focus();
  await expect(option(emulator, 'Boot from Local Disk')).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Home');
  while (await option(emulator, `Plain ${data.suffix}`).getAttribute('aria-selected') !== 'true') await page.keyboard.press('ArrowDown');
  await expect(option(emulator, hostileName)).toBeVisible();

  await menu.focus();
  await page.keyboard.press('ArrowDown');
  await expect(option(emulator, `Plain ${data.suffix}`)).toHaveAttribute('aria-selected', 'false');
  await page.keyboard.press('ArrowUp');
  await expect(option(emulator, `Plain ${data.suffix}`)).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Enter');
  await expect(outcome).toContainText(data.files.plain);
  await expect(outcome.getByRole('heading')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(menu).toBeFocused();

  await option(emulator, new RegExp(`Rescue ${data.suffix}`)).click();
  await expect(option(emulator, `Grouped ${data.suffix}`)).toBeVisible();
  await expect(option(emulator, `Plain ${data.suffix}`)).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(option(emulator, `Plain ${data.suffix}`)).toBeVisible();
  await option(emulator, new RegExp(`Rescue ${data.suffix}`)).click();
  await expect(option(emulator, `Grouped ${data.suffix}`)).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await expect(option(emulator, 'Back to Main Menu')).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Enter');
  await expect(option(emulator, `Plain ${data.suffix}`)).toBeVisible();

  await option(emulator, 'Reboot').click();
  await expect(outcome).toContainText('The client would restart');
  await outcome.getByRole('button', { name: 'Back to the menu' }).click();
  await option(emulator, 'Drop to iPXE shell').click();
  await expect(outcome).toContainText('The client would open the iPXE shell');
  await outcome.getByRole('button', { name: 'Start again' }).click();
  await option(emulator, 'Boot from Local Disk').click();
  await expect(outcome).toContainText('The client would carry on to its local disk');
  await emulator.getByLabel('Firmware').selectOption('pcbios');
  await option(emulator, 'Boot from Local Disk').click();
  await expect(outcome).toContainText('0x80');

  expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();
  expect(requests.filter(url => bootEndpoints.test(new URL(url).pathname) && !new URL(url).pathname.startsWith('/api/'))).toEqual([]);
  expect(await state()).toEqual(before);
  await data.cleanup();
});

test('the countdown is held until started and then chooses the default entry', async ({ page }) => {
  await loginAsAdmin(page);
  await runScript(page, '#!ipxe\nmenu Short\nitem one First entry\nitem two Second entry\nchoose --timeout 2000 --default two picked && goto ${picked}\n:one\nreboot\n:two\npoweroff\n');
  const emulator = page.locator('#script-emulator');
  await page.waitForTimeout(3000);
  await expect(option(emulator, 'Second entry')).toBeVisible();
  await emulator.getByRole('button', { name: 'Run the countdown' }).click();
  await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('The client would switch off');
});

test('unsaved settings appear in the preview, marked as unsaved', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'boot-menu');
  const emulator = page.locator('#boot-menu-emulator');
  const saved = await page.inputValue('#theme-title');
  await expect(emulator.getByRole('listbox', { name: saved })).toBeVisible();
  await expect(page.locator('#boot-menu-draft')).toBeHidden();
  await page.fill('#theme-title', 'Not saved yet');
  await page.selectOption('#theme-default-item', 'reboot');
  await expect(emulator.getByRole('listbox', { name: 'Not saved yet' })).toBeVisible();
  await expect(option(emulator, 'Reboot')).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('#boot-menu-draft')).toBeVisible();
  expect((await api(page, 'GET', 'theme')).title).toBe(saved);
  await page.getByRole('button', { name: 'Open with script' }).click();
  await expect(page.locator('#menu-preview-draft')).toBeVisible();
  await page.getByRole('tab', { name: 'Script', exact: true }).click();
  await expect(page.locator('#menu-preview-script')).toContainText('menu Not saved yet');
  await expect(page.locator('#menu-preview-emulator')).toBeHidden();
  await page.getByRole('tab', { name: 'Emulator', exact: true }).focus();
  await page.keyboard.press('ArrowLeft');
  await expect(page.locator('#menu-preview-script')).toBeVisible();
  await page.locator('#menu-preview-modal .modal-close').first().click();
  await page.fill('#theme-title', saved);
  await page.selectOption('#theme-default-item', 'local');
  await expect(page.locator('#boot-menu-draft')).toBeHidden();
  await expect(emulator.getByRole('listbox', { name: saved })).toBeVisible();
});

test('unsupported commands, unknown settings and endless loops are explained', async ({ page }) => {
  await loginAsAdmin(page);
  let emulator = await runScript(page, '#!ipxe\nset missing ${net0/dhcp-server}\nfrobnicate now || echo carried on\nconsole --picture http://192.0.2.1/back.png ||\nmenu Custom\nitem --key x exit Leave <b>now</b>\nitem only Other\nchoose picked && goto ${picked}\n:exit\nexit\n:only\ngoto nowhere\n');
  await expect(emulator).toContainText('The emulator does not know this command and treats it as failed: frobnicate');
  await expect(emulator).toContainText('The emulator does not know the client setting net0/dhcp-server');
  await expect(emulator).toContainText('The background picture is not shown');
  await expect(emulator).toContainText('Shortcut keys: x = Leave <b>now</b>');
  await expect(emulator.locator('b')).toHaveCount(0);
  await option(emulator, 'Other').click();
  await expect(emulator).toContainText('The script jumps to a label that does not exist: nowhere');
  await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('The script stopped with an error');
  await emulator.getByRole('button', { name: 'Back to the menu' }).click();
  await emulator.getByRole('listbox').focus();
  await page.keyboard.press('x');
  await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('The script ended');

  emulator = await runScript(page, '#!ipxe\n:start\necho again\ngoto start\n');
  await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('The script goes round in circles');

  emulator = await runScript(page, '#!ipxe\nset a ${b}\nset b:string ${a}\nkernel http://192.0.2.1/vmlinuz quiet splash\ninitrd http://192.0.2.1/initrd.img\nboot || goto failed\n:failed\necho The boot failed\nprompt Press a key\nreboot\n');
  const result = emulator.getByRole('region', { name: 'Result' });
  await expect(result).toContainText('http://192.0.2.1/vmlinuz');
  await expect(result).toContainText('quiet splash');
  await expect(result).toContainText('http://192.0.2.1/initrd.img');
  await result.getByRole('button', { name: 'Carry on as if it failed' }).click();
  await expect(emulator.getByRole('group', { name: 'Emulated client screen' })).toContainText('The boot failed');
  await page.keyboard.press('Enter');
  await expect(result).toContainText('The client would restart');
});

test('a read-only viewer can use the emulator but not change settings', async ({ page }) => {
  await loginAsViewer(page);
  await openTab(page, 'boot-menu');
  const emulator = page.locator('#boot-menu-emulator');
  await expect(emulator.getByRole('listbox')).toBeVisible();
  await expect(page.locator('#theme-title')).toBeDisabled();
  await expect(page.locator('#theme-form button[type="submit"]')).toBeHidden();
  await option(emulator, 'Reboot').click();
  await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('The client would restart');
  await page.getByRole('button', { name: 'Open with script' }).click();
  await expect(page.locator('#menu-preview-emulator').getByRole('listbox')).toBeFocused();
});

test('Tab leaves the emulated screen and closing the preview stops it', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'boot-menu');
  await page.locator('#boot-menu-emulator').getByRole('listbox').focus();
  await page.keyboard.press('Tab');
  await expect(page.locator('#boot-menu-emulator').getByRole('listbox')).not.toBeFocused();
  await page.getByRole('button', { name: 'Open with script' }).click();
  const preview = page.locator('#menu-preview-emulator');
  await expect(preview.getByRole('listbox')).toBeVisible();
  await page.locator('#menu-preview-modal .modal-close').first().click();
  await expect(page.locator('#menu-preview-modal')).toBeHidden();
  await expect(preview.locator('.emulator-surface')).toHaveCount(0);
});

test('real passwords unlock the emulated menu and images without leaving a trace', async ({ page, baseURL }) => {
  test.skip(!baseURL?.startsWith('https:'), 'Boot passwords need the HTTPS admin listener');
  await loginAsAdmin(page);
  const data = await fixtures(page);
  const secrets = { menu: 'menu&=%word', image: 'image&=%word', wrong: 'wrong-guess' };
  await api(page, 'PUT', `images?filename=${encodeURIComponent(data.files.plain)}`, { boot_password: secrets.image });
  const theme = await api(page, 'GET', 'theme');
  await api(page, 'PUT', 'theme', { ...theme, boot_password: secrets.menu });
  const requests: { url: string; method: string }[] = [];
  page.on('request', request => requests.push({ url: request.url(), method: request.method() }));
  try {
    await page.reload();
    const emulator = await openEmulator(page, data.mac);
    const outcome = emulator.getByRole('region', { name: 'Result' });
    await expect(option(emulator, `Plain ${data.suffix}`)).toHaveCount(0);
    const enter = async (password: string) => {
      const field = emulator.locator('input[type="password"]');
      await field.focus();
      await page.keyboard.type(password);
      await expect(emulator.locator('.emulator-screen')).not.toContainText(password);
      await page.keyboard.press('Enter');
    };
    await option(emulator, 'Enter network-boot menu').click();
    await enter(secrets.wrong);
    await expect(option(emulator, 'Enter network-boot menu').or(emulator.locator('input[type="password"]')).first()).toBeVisible();
    await expect(option(emulator, `Plain ${data.suffix}`)).toHaveCount(0);
    await expect(emulator.locator('.emulator-notes')).toContainText('Bootimus refused the request');
    if (await option(emulator, 'Enter network-boot menu').count()) await option(emulator, 'Enter network-boot menu').click();
    await enter(secrets.menu);
    await option(emulator, new RegExp(`Plain ${data.suffix}`)).click();
    await enter(secrets.image);
    await expect(outcome).toContainText(data.files.plain);
    expect(requests.filter(request => Object.values(secrets).some(secret => decodeURIComponent(request.url).includes(secret)))).toEqual([]);
    expect(await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }))).not.toContain(secrets.menu);
    const audit = JSON.stringify(await api(page, 'GET', 'audit'));
    const logs = await page.evaluate(async () => (await (window as any).authFetch('/api/logs/buffer')).text());
    for (const secret of Object.values(secrets)) {
      expect(audit).not.toContain(secret);
      expect(logs).not.toContain(secret);
    }
    expect(logs).toContain('tested a boot password');
  } finally {
    await api(page, 'PUT', 'theme', { ...theme, boot_password: '' });
    await data.cleanup();
  }
});

test('a viewer sees the password prompt and learns who can test it', async ({ page, baseURL }) => {
  test.skip(!baseURL?.startsWith('https:'), 'Boot passwords need the HTTPS admin listener');
  await loginAsAdmin(page);
  const theme = await api(page, 'GET', 'theme');
  await api(page, 'PUT', 'theme', { ...theme, boot_password: 'viewer-test' });
  try {
    const viewer = await page.context().browser()!.newContext({ ignoreHTTPSErrors: true, baseURL });
    const other = await viewer.newPage();
    const posts: string[] = [];
    other.on('request', request => { if (request.method() === 'POST' && request.url().includes('menu-preview')) posts.push(request.url()); });
    await loginAsViewer(other);
    await openTab(other, 'boot-menu');
    const emulator = other.locator('#boot-menu-emulator');
    await option(emulator, 'Enter network-boot menu').click();
    await expect(emulator).toContainText('Testing a password needs an administrator account.');
    await emulator.locator('input[type="password"]').fill('viewer-test');
    await emulator.locator('input[type="password"]').press('Enter');
    await expect(emulator.getByRole('region', { name: 'Result' })).toContainText('An administrator can test this password');
    expect(posts).toEqual([]);
    await viewer.close();
  } finally {
    await api(page, 'PUT', 'theme', { ...theme, boot_password: '' });
  }
});

test('the emulator tells screen readers what is selected and never traps the keyboard', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'boot-menu');
  const emulator = page.locator('#boot-menu-emulator');
  const menu = emulator.getByRole('listbox');
  const selection = emulator.locator('.emulator-selection');
  const described = async (locator: Locator) => locator.evaluate(element => element.getAttribute('aria-describedby')!.split(' ').map(id => document.getElementById(id)!.textContent).join(' '));
  await expect(menu).toHaveAccessibleName(/^Emulated boot menu: /);
  expect(await described(menu)).toContain('Press Tab or Shift+Tab to leave the screen.');
  await expect(selection).toHaveText(/^Selected: Boot from Local Disk, \d+ of \d+$/);
  await menu.focus();
  await page.keyboard.press('End');
  await expect(selection).toHaveText(/^Selected: Reboot, (\d+) of \1$/);
  const active = await menu.getAttribute('aria-activedescendant');
  await expect(page.locator(`[id="${active}"]`)).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator(`[id="${active}"]`)).toHaveAccessibleName('Reboot');
  await expect(emulator.getByRole('group', { name: 'Options:' }).getByRole('option')).toHaveCount(3);

  await page.keyboard.press('Shift+Tab');
  await expect(emulator.getByRole('button', { name: 'Esc', exact: true })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(menu).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(menu).not.toBeFocused();

  await emulator.getByRole('button', { name: 'Up', exact: true }).click();
  await expect(selection).toContainText('Drop to iPXE shell');
  await expect(emulator.getByRole('button', { name: 'Up', exact: true })).toBeFocused();
  await emulator.getByRole('button', { name: 'Enter', exact: true }).click();
  const heading = emulator.getByRole('region', { name: 'Result' }).getByRole('heading');
  await expect(heading).toBeFocused();
  await expect(heading).toHaveText('The client would open the iPXE shell');
  for (const button of await emulator.getByRole('button').all()) {
    if (!await button.isVisible()) continue;
    const box = (await button.boundingBox())!;
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(24);
  }
});

test('a running countdown is not announced every second', async ({ page }) => {
  await loginAsAdmin(page);
  const emulator = await runScript(page, '#!ipxe\nmenu Slow\nitem one First entry\nitem two Second entry\nchoose --timeout 60000 picked\n');
  await emulator.getByRole('button', { name: 'Run the countdown' }).click();
  await expect(emulator.getByRole('status')).toContainText('The countdown is running');
  await page.evaluate(() => {
    (window as any).announcements = 0;
    const observer = new MutationObserver(records => { (window as any).announcements += records.length; });
    for (const live of document.querySelectorAll('#script-emulator [role="status"], #script-emulator [role="log"]')) observer.observe(live, { childList: true, characterData: true, subtree: true });
  });
  const row = emulator.getByRole('option', { name: 'First entry' });
  await expect(row).toContainText('(5');
  await expect(row).toContainText('(56)');
  expect(await page.evaluate(() => (window as any).announcements)).toBe(0);
});

test('a refused password is explained next to its field', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'boot-menu');
  const field = page.locator('#theme-boot-password');
  await expect(field).toHaveAccessibleDescription(/No password set\..*No \+, ; or spaces/);
  await field.fill('not allowed');
  await page.locator('#theme-form button[type="submit"]').click();
  await expect(field).toBeFocused();
  await expect(field).toHaveAttribute('aria-invalid', 'true');
  await expect(field).toHaveAccessibleDescription(/^Boot passwords must not contain/);
});

test('the Boot Menu page fits a 320 pixel wide screen', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'boot-menu');
  await page.setViewportSize({ width: 320, height: 800 });
  await expect(page.locator('#boot-menu-emulator').getByRole('listbox')).toBeVisible();
  const tooWide = await page.locator('#boot-menu-tab').evaluate(tab => [...tab.querySelectorAll<HTMLElement>('*')]
    .filter(element => !element.closest('.emulator-frame, .emulator-log') && element.offsetParent && element.getBoundingClientRect().right > tab.getBoundingClientRect().right + 1)
    .map(element => element.id || element.className));
  expect(tooWide).toEqual([]);
});
