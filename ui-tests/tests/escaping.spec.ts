import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import type { Page } from '@playwright/test';
import { expect, loginAsAdmin, openTab, randomMAC, test, uniqueSuffix } from './helpers';

const script = resolve(__dirname, '../../web/static/app.js');
const markup = readFileSync(resolve(__dirname, '../../web/static/index.html'), 'utf8')
  .replace(/<script\b[^>]*>[\s\S]*?<\/script>/g, '')
  .replace(/<link\b[^>]*>/g, '');

const payloads = [
  'quote" data-xss="1',
  "apos');window.__xss=1;//",
  "slash\\');window.__xss=1;//",
  'tag<img src=x onerror=window.__xss=1>&amp;',
];
const combined = payloads.join(' ');

async function loadApp(page: Page) {
  await page.route('http://bootimus.test/', route => route.fulfill({ contentType: 'text/html', body: markup }));
  await page.goto('http://bootimus.test/');
  await page.addScriptTag({ path: script });
}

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

async function reloadApp(page: Page) {
  await page.reload();
  await expect(page.locator('#main-app')).toBeVisible();
}

function recordDialogs(page: Page) {
  const messages: string[] = [];
  page.on('dialog', dialog => { messages.push(dialog.message()); });
  return messages;
}

async function expectNothingInjected(page: Page) {
  await expect(page.locator('[data-xss]')).toHaveCount(0);
  expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();
}

test('escapeHtml keeps a value inside text and quoted attributes', async ({ page }) => {
  await loadApp(page);
  const values = [...payloads, combined, `&<>"'`, 'plain', ''];
  const rendered = await page.evaluate(values => values.map(value => {
    const escapeHtml = (window as any).escapeHtml as (v: unknown) => string;
    const host = document.createElement('div');
    host.innerHTML = `<span title="${escapeHtml(value)}" data-single='${escapeHtml(value)}'>${escapeHtml(value)}</span>`;
    document.body.appendChild(host);
    const span = host.firstElementChild!;
    const result = {
      title: span.getAttribute('title'),
      single: span.getAttribute('data-single'),
      text: span.textContent,
      attributes: span.attributes.length,
      elements: host.querySelectorAll('*').length,
    };
    host.remove();
    return result;
  }), values);
  expect(rendered).toEqual(values.map(value => ({ title: value, single: value, text: value, attributes: 2, elements: 1 })));
  await expectNothingInjected(page);

  const scalars = await page.evaluate(() => {
    const escapeHtml = (window as any).escapeHtml as (v: unknown) => string;
    return [escapeHtml(`&<>"'`), escapeHtml(null), escapeHtml(undefined), escapeHtml(0), escapeHtml(42), escapeHtml(false)];
  });
  expect(scalars).toEqual(['&amp;&lt;&gt;&quot;&#39;', '', '', '0', '42', 'false']);
});

test('jsArg passes a value to an inline handler unchanged', async ({ page }) => {
  await loadApp(page);
  const values: unknown[] = [
    ...payloads, combined, '', 'line\nbreak\ttab', 'separator\u2028\u2029', '</script><script>window.__xss=1</script>',
    0, 42, -1.5, true, false, null,
    { id: 7, username: combined, is_admin: false, nested: ["o'brien", 'back\\slash', '"quoted"'] },
    [combined, 1, null],
  ];
  const received = await page.evaluate(values => values.map(value => {
    const jsArg = (window as any).jsArg as (v: unknown) => string;
    const results: unknown[] = [];
    for (const quote of ['"', "'"]) {
      const host = document.createElement('div');
      host.innerHTML = `<button type="button" onclick=${quote}window.__received = [${jsArg(value)}]${quote}>x</button>`;
      document.body.appendChild(host);
      const button = host.querySelector('button')!;
      button.click();
      results.push({ args: (window as any).__received, attributes: button.attributes.length, elements: host.querySelectorAll('*').length });
      delete (window as any).__received;
      host.remove();
    }
    return results;
  }), values);
  const expected = values.map(value => [
    { args: [value], attributes: 2, elements: 1 },
    { args: [value], attributes: 2, elements: 1 },
  ]);
  expect(received).toEqual(expected);
  expect(await page.evaluate(() => (window as any).jsArg(undefined))).toBe('undefined');
  await expectNothingInjected(page);
});

test('API tokens with markup and quotes in their names render and can be revoked', async ({ page }) => {
  await loginAsAdmin(page);
  const dialogs = recordDialogs(page);
  const suffix = uniqueSuffix();
  const names = payloads.map(payload => `${suffix} ${payload}`);
  for (const name of names) await api(page, 'POST', 'tokens', { name, scope: 'read' });
  await reloadApp(page);
  await openTab(page, 'users');
  for (const name of names) {
    const row = page.locator('#api-tokens-table tr', { has: page.getByText(name, { exact: true }) });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('Active');
    await row.getByRole('button', { name: 'Revoke' }).click();
    await expect(row).toContainText('Revoked');
    expect(dialogs.pop()).toContain(`"${name}"`);
    await expectNothingInjected(page);
  }
});

test('users with markup and quotes in their names can be edited and deleted', async ({ page }) => {
  await loginAsAdmin(page);
  const dialogs = recordDialogs(page);
  const suffix = uniqueSuffix();
  const usernames = payloads.map(payload => `${suffix} ${payload}`);
  for (const username of usernames) {
    await api(page, 'POST', 'users', { username, password: `pw-${uniqueSuffix()}-${uniqueSuffix()}`, is_admin: false, enabled: true });
  }
  await reloadApp(page);
  await openTab(page, 'users');
  for (const username of usernames) {
    const row = page.locator('#users-table tr', { has: page.getByText(username, { exact: true }) });
    await expect(row).toHaveCount(1);

    await row.getByRole('button', { name: 'Edit' }).click();
    await expect(page.locator('#edit-user-modal')).toBeVisible();
    await expect(page.locator('#edit-user-form [name="username"]')).toHaveValue(username);
    await page.evaluate(() => (window as any).closeModal('edit-user-modal'));

    await row.getByRole('button', { name: 'Reset Password' }).click();
    await expect(page.locator('#reset-password-modal')).toBeVisible();
    await expect(page.locator('#reset-password-form [name="username"]')).toHaveValue(username);
    await page.evaluate(() => (window as any).closeModal('reset-password-modal'));

    const deleted = page.waitForResponse(response => response.url().includes('/api/users?username=') && response.request().method() === 'DELETE');
    await row.getByRole('button', { name: 'Delete' }).click();
    const response = await deleted;
    expect(new URL(response.url()).searchParams.get('username')).toBe(username);
    expect(response.ok()).toBeTruthy();
    await expect(row).toHaveCount(0);
    expect(dialogs.pop()).toContain(`"${username}"`);
    await expectNothingInjected(page);
  }
});

test('custom tools with markup and quotes in their names keep working controls', async ({ page }) => {
  await loginAsAdmin(page);
  const dialogs = recordDialogs(page);
  const suffix = uniqueSuffix();
  const tools = payloads.map((payload, index) => ({ name: `${suffix} ${payload}`, displayName: `ui-tool-${suffix}-${index}` }));
  for (const tool of tools) {
    await api(page, 'POST', 'tools/custom', { name: tool.name, display_name: tool.displayName, description: combined, version: '1', download_url: 'http://127.0.0.1:9/tool.bin' });
  }
  await openTab(page, 'tools');
  for (const tool of tools) {
    const card = page.locator('#tools-list > div', { hasText: tool.displayName });
    await expect(card).toHaveCount(1);
    await expect(card).toContainText(combined);
    expect(await page.evaluate(name => {
      const input = document.getElementById('tool-url-' + name) as HTMLInputElement | null;
      return input && input.value;
    }, tool.name)).toBe('http://127.0.0.1:9/tool.bin');

    const saved = page.waitForRequest(request => request.url().endsWith('/api/tools/url') && request.method() === 'POST');
    await card.getByRole('button', { name: 'Save URL' }).click();
    expect((await saved).postDataJSON()).toEqual({ name: tool.name, url: 'http://127.0.0.1:9/tool.bin' });

    const removed = page.waitForResponse(response => response.url().includes('/api/tools/custom/delete?name=') && response.request().method() === 'DELETE');
    await card.getByRole('button', { name: 'Remove' }).click();
    const response = await removed;
    expect(new URL(response.url()).searchParams.get('name')).toBe(tool.name);
    expect(response.ok()).toBeTruthy();
    await expect(card).toHaveCount(0);
    expect(dialogs.pop()).toContain(`"${tool.name}"`);
    await expectNothingInjected(page);
  }
});

test('client and image names with markup and quotes render as text', async ({ page }) => {
  await loginAsAdmin(page);
  const suffix = uniqueSuffix();
  const clientName = `${suffix} ${combined}`;
  const imageName = `image ${suffix} ${combined}`;
  const mac = randomMAC();
  const filename = `escaping-${suffix}.iso`;

  await openTab(page, 'images');
  await page.getByRole('button', { name: 'Upload ISO', exact: true }).click();
  await page.locator('#file-input').setInputFiles({ name: filename, mimeType: 'application/octet-stream', buffer: Buffer.alloc(4096) });
  const upload = page.waitForResponse(response => response.url().includes('/api/images/upload') && response.request().method() === 'POST');
  await page.locator('#upload-form button[type="submit"]').click();
  expect((await upload).ok()).toBeTruthy();
  await api(page, 'PUT', `images?filename=${filename}`, { name: imageName });
  await api(page, 'POST', 'clients', { mac_address: mac, name: clientName });

  await reloadApp(page);
  await openTab(page, 'images');
  const imageRow = page.locator('#images-table tr[onclick]', { has: page.getByText(filename, { exact: true }) });
  await expect(imageRow.getByText(imageName, { exact: true })).toBeVisible();
  await expectNothingInjected(page);
  await imageRow.getByText(filename, { exact: true }).click();
  await expect(page.locator('#image-properties-modal')).toBeVisible();
  await expect(page.locator('#image-props-display-name')).toHaveValue(imageName);
  await page.evaluate(() => (window as any).closeModal('image-properties-modal'));

  await openTab(page, 'clients');
  const clientRow = page.locator('#clients-table tr.row-clickable', { hasText: mac });
  await expect(clientRow.getByText(clientName, { exact: true })).toBeVisible();
  await expectNothingInjected(page);
  await clientRow.getByText(mac, { exact: true }).click();
  await expect(page.locator('#client-detail-tab')).toBeVisible();
  await expect(page.locator('#client-detail-header h1')).toHaveText(clientName);
  await page.locator('#client-detail-actions button', { hasText: 'Edit' }).click();
  await expect(page.locator('#edit-images-select option', { hasText: imageName })).toHaveAttribute('value', filename);
  await expectNothingInjected(page);
});
