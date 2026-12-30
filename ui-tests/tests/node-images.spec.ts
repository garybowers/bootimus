import { randomBytes } from 'node:crypto';
import { createServer, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Page } from '@playwright/test';
import { api, removeTestData, scan, setTheme, settle, testSuffix, themes } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, randomMAC, test } from './helpers';

type Factory = {
  link: (options?: { version?: string; arch?: string; token?: boolean; suffix?: string }) => string;
  secrets: string[];
  hold: (held: boolean) => void;
  building: (value: boolean) => void;
  linkRequests: () => number;
  failing: (status: number) => void;
  close: () => Promise<void>;
};

const kernel = Buffer.alloc(8192, 'k');
const initramfs = Buffer.alloc(16384, 'i');

async function startFactory(): Promise<Factory> {
  const joining = randomBytes(32).toString('hex');
  const plain = randomBytes(32).toString('hex');
  const token = `join${randomBytes(20).toString('hex')}`;
  let held = false;
  let failure = 0;
  let building = false;
  let linkRequests = 0;
  let unbuilt: Array<() => void> = [];
  let waiting: ServerResponse[] = [];
  const release = () => {
    waiting.forEach((res) => res.end(initramfs.subarray(8192)));
    waiting = [];
  };
  const server: Server = createServer(async (req, res) => {
    const base = `http://${req.headers.host}`;
    const [, kind, schematic, version, file] = (req.url || '').split('?')[0].split('/');
    if (failure && kind === 'image') {
      res.statusCode = failure;
      res.end('unavailable');
      return;
    }
    if (kind === 'pxe' && [joining, plain].includes(schematic)) {
      const arch = file.replace('metal-', '');
      const args = ['talos.platform=metal', 'console=tty0'];
      if (schematic === joining) args.push(`siderolink.api=https://omni.example.test?jointoken=${token}`, 'talos.logging.kernel=tcp://[fdae:41e4:649b:9303::1]:8092');
      linkRequests++;
      if (building) await new Promise<void>((resolve) => unbuilt.push(resolve));
      res.setHeader('Content-Type', 'text/plain; charset=utf-8');
      res.end(`#!ipxe\n\nimgfree\nkernel ${base}/image/${schematic}/${version}/kernel-${arch} ${args.join(' ')}\ninitrd ${base}/image/${schematic}/${version}/initramfs-${arch}.xz\nboot\n`);
      return;
    }
    if (kind === 'image' && file.startsWith('kernel-')) {
      res.setHeader('Content-Length', kernel.length);
      res.end(kernel);
      return;
    }
    if (kind === 'image' && file.startsWith('initramfs-')) {
      res.setHeader('Content-Length', initramfs.length);
      if (!held) {
        res.end(initramfs);
        return;
      }
      res.write(initramfs.subarray(0, 8192));
      waiting.push(res);
      return;
    }
    res.statusCode = 404;
    res.end();
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return {
    link: ({ version = 'v1.15.0', arch = 'amd64', token: joins = true, suffix = '' } = {}) => `${url}/pxe/${joins ? joining : plain}/${version}/metal-${arch}${suffix}`,
    secrets: [token, joining],
    hold: (value) => {
      held = value;
      if (!value) release();
    },
    building: (value) => {
      building = value;
      if (!value) unbuilt.splice(0).forEach((finish) => finish());
    },
    linkRequests: () => linkRequests,
    failing: (status) => {
      failure = status;
    },
    close: () =>
      new Promise((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      }),
  };
}

function watchForSecrets(page: Page, secrets: string[]) {
  const leaks: string[] = [];
  const reads: Array<Promise<void>> = [];
  page.on('response', (response) => {
    if (!response.url().includes('/api/')) return;
    reads.push(
      response.text().then(
        (body) => {
          if (secrets.some((secret) => body.includes(secret))) leaks.push(response.url());
        },
        () => undefined,
      ),
    );
  });
  return async () => {
    await Promise.all(reads);
    expect(leaks, 'API responses holding a secret').toEqual([]);
    const shown = await page.evaluate(() => document.documentElement.outerHTML + [...document.querySelectorAll('input, textarea')].map((field) => (field as HTMLInputElement).value).join(' ') + JSON.stringify(localStorage) + JSON.stringify(sessionStorage));
    for (const secret of secrets) expect(shown.includes(secret), 'secret in the page').toBe(false);
  };
}

async function expectAccessible(page: Page) {
  for (const theme of themes) {
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page), theme).toEqual([]);
  }
}

const imageRow = (page: Page, name: string) => page.locator('#node-images-table tbody tr').filter({ hasText: name });
const nodeRow = (page: Page, mac: string) => page.locator('#joining-nodes-table tbody tr').filter({ hasText: mac });
const refreshMachines = (page: Page) => page.locator('#clusters-tab .card').filter({ has: page.locator('#joining-nodes-table') }).getByRole('button', { name: 'Refresh' }).click();
const networkBoot = (mac: string) => fetch(`http://127.0.0.1:${process.env.BOOTIMUS_UI_HTTP_PORT || '18080'}/menu.ipxe?mac=${mac}`).then((res) => res.text());
const toast = (page: Page, text: string) => page.locator('#notification-container .notification').filter({ hasText: text });

async function addFromLink(page: Page, link: string, name: string) {
  await page.getByRole('button', { name: 'Add Node Image' }).click();
  const dialog = page.getByRole('dialog', { name: 'Add Node Image' });
  await expect(dialog.getByLabel('PXE link', { exact: true }).and(page.locator('input'))).toBeFocused();
  await page.fill('#node-image-link', link);
  await page.fill('#node-image-link-name', name);
  await dialog.getByRole('button', { name: 'Add and Download' }).click();
}

test.describe.configure({ timeout: 120_000 });
test.afterEach(async ({ page, request }) => {
  await page.evaluate(`(async () => {
    for (const node of (await (await authFetch('/api/node-images/nodes')).json()).data || []) {
      await authFetch('/api/clusters/nodes/unassign', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mac: node.mac_address }) });
      await authFetch('/api/clients?mac=' + encodeURIComponent(node.mac_address), { method: 'DELETE' });
    }
  })()`).catch(() => undefined);
  await removeTestData(request);
});

test('machines are booted into Omni from a pasted PXE link', async ({ page }) => {
  const factory = await startFactory();
  const noSecrets = watchForSecrets(page, factory.secrets);
  const suffix = testSuffix();
  const name = `omni-${suffix}`;
  const known = randomMAC();
  const typed = randomMAC();
  const blocked = randomMAC();
  const row = imageRow(page, name);
  const machines = page.getByRole('dialog', { name: 'Boot Machines into Omni' });
  try {
    await loginAsAdmin(page);
    await api(page, 'POST', 'clients', { mac_address: known, name: `rack-${suffix}`, enabled: true });
    await api(page, 'POST', 'clients', { mac_address: blocked, name: `member-${suffix}`, enabled: true });
    const cluster = await api(page, 'POST', 'clusters', { name: `cluster-${suffix}` });
    await api(page, 'POST', 'clusters/nodes/assign', { mac: blocked, cluster_id: cluster.id, role: 'worker' });
    await openTab(page, 'clusters');

    factory.hold(true);
    await addFromLink(page, factory.link({ suffix: '-secureboot' }), name);
    const field = page.locator('#node-image-link');
    await expect(field).toHaveAttribute('aria-invalid', 'true');
    await expect(field).toBeFocused();
    await expect(page.locator('#node-image-modal .field-error')).toContainText(/Secure ?Boot/i);
    await expectAccessible(page);
    await field.fill(factory.link());
    await expect(field).not.toHaveAttribute('aria-invalid', 'true');
    await page.getByRole('button', { name: 'Add and Download' }).click();
    await expect(page.locator('#node-image-modal')).not.toHaveClass(/active/);
    await expect(field).toHaveValue('');
    await expect(row.getByRole('progressbar')).toBeVisible();
    await expect(row).toContainText('Downloading');
    await expect(row).toContainText('v1.15.0 · amd64');
    await expect(row).toContainText('127.0.0.1');
    await expect(row.getByRole('button', { name: 'Boot Machines' })).toHaveCount(0);
    await expect(page.locator('#jobs-button')).toHaveAccessibleName('Jobs, 1 running or waiting');
    await expectAccessible(page);
    await noSecrets();
    factory.hold(false);
    await expect(row).toContainText('Ready');
    await expect(row).toContainText('Joins by itself: join token included');
    await expect(toast(page, `Node image download finished: ${name}`)).toBeVisible();

    await row.getByRole('button', { name: 'Boot Machines' }).click();
    await expect(machines).toBeVisible();
    await expect(machines.getByLabel('Node image')).toContainText(name);
    await machines.getByRole('button', { name: 'Boot into Omni' }).click();
    await expect(page.locator('#node-machines-macs')).toBeFocused();
    await expect(machines).toContainText('Choose at least one machine');
    await page.fill('#node-machines-macs', 'not-a-mac');
    await machines.getByRole('button', { name: 'Boot into Omni' }).click();
    await expect(machines).toContainText('This is not a MAC address: not:a:mac');
    await expect(machines.getByRole('checkbox', { name: new RegExp(`member-${suffix}.*belongs to a cluster`) })).toBeDisabled();
    await machines.getByLabel('Filter machines').fill(`rack-${suffix}`);
    await expect(machines.locator('.node-pick:visible')).toHaveCount(1);
    await machines.getByRole('checkbox', { name: new RegExp(`rack-${suffix}`) }).check();
    await expect(machines).toContainText('Selected: 1');
    await page.fill('#node-machines-macs', `${typed.toUpperCase().replaceAll(':', '-')}\n${blocked}`);
    await expectAccessible(page);
    await machines.getByRole('button', { name: 'Boot into Omni' }).click();
    await expect(page.locator('#node-machines-result-title')).toHaveText('Machines ready: 2 · Refused: 1');
    await expect(page.locator('#node-machines-result-title')).toBeFocused();
    const refused = page.locator('#node-machines-results li').filter({ hasText: blocked });
    await expect(refused).toContainText('Refused');
    await expect(refused.locator('.node-problem')).toContainText(/cluster/i);
    await expect(machines).toContainText('A UEFI machine that restarts before Omni has installed Talos');
    await expectAccessible(page);
    await machines.getByRole('button', { name: 'Try the Refused Ones Again' }).click();
    await expect(page.locator('#node-machines-macs')).toHaveValue(blocked);
    await page.keyboard.press('Escape');

    await expect(row.locator('td').nth(4)).toHaveText('2');
    await expect(nodeRow(page, known)).toContainText(name);
    await expect(nodeRow(page, known)).toContainText('Waiting for network boot');
    await expect(nodeRow(page, typed)).toContainText('Waiting for network boot');
    await nodeRow(page, known).getByRole('button', { name: 'Mark Installed' }).click();
    await expect(nodeRow(page, known)).toContainText('It starts from its own disk');
    await expect(nodeRow(page, known).getByRole('button', { name: 'Mark Installed' })).toHaveCount(0);
    await nodeRow(page, known).getByRole('button', { name: 'Boot into Omni Again' }).click();
    await expect(nodeRow(page, known)).toContainText('Waiting for network boot');
    await expectAccessible(page);

    await row.getByRole('button', { name: 'Delete' }).click();
    await expect(page.locator('#notification-container .notification-error')).toBeVisible();
    await expect(row).toHaveCount(1);

    await api(page, 'GET', `clients/menu-preview?mac=${encodeURIComponent(known)}`);
    await noSecrets();
    const joinScript = await networkBoot(known);
    expect(joinScript).toContain(factory.secrets[0]);
    expect(joinScript).not.toContain(factory.secrets[1]);
    for (const [, url] of joinScript.matchAll(/^(?:kernel|initrd) (\S+)/gm)) expect((await fetch(url).then((res) => res.arrayBuffer())).byteLength).toBeGreaterThan(0);
    await refreshMachines(page);
    await expect(nodeRow(page, known)).toContainText('Booted into Omni');
    await expectAccessible(page);
    expect(await networkBoot(known)).not.toContain(factory.secrets[0]);
    await refreshMachines(page);
    await expect(nodeRow(page, known)).toContainText('It starts from its own disk');
    expect(await networkBoot(randomMAC())).not.toContain(factory.secrets[0]);

    factory.hold(true);
    await row.getByRole('button', { name: 'Update' }).click();
    const update = page.getByRole('dialog', { name: `Update ${name}` });
    await expect(update.getByRole('tab')).toHaveCount(0);
    await expect(page.locator('#node-image-link')).toHaveValue('');
    await expectAccessible(page);
    await page.fill('#node-image-link', factory.link({ version: 'v1.15.1' }));
    await update.getByRole('button', { name: 'Download Update' }).click();
    await expect(row).toContainText('Downloading an update');
    await expect(row).toContainText('Ready');
    factory.hold(false);
    await expect(row).toContainText('v1.15.1');
    await expect(row).not.toContainText('Downloading an update');

    await page.evaluate((mac) => (window as any).showClientDetail(mac), known);
    await expect(page.locator('#client-detail-provisioning')).toContainText(name);
    await expect(page.locator('#client-detail-provisioning')).toContainText('It starts from its own disk');
    await openTab(page, 'audit');
    await page.waitForLoadState('networkidle');
    await openTab(page, 'logs');
    await page.waitForLoadState('networkidle');
    await noSecrets();

    await openTab(page, 'clusters');
    for (const mac of [known, typed]) {
      await nodeRow(page, mac).getByRole('button', { name: 'Remove' }).click();
      await expect(nodeRow(page, mac)).toHaveCount(0);
    }
    await row.getByRole('button', { name: 'Delete' }).click();
    await expect(row).toHaveCount(0);
    await noSecrets();
  } finally {
    await factory.close();
  }
});

test('a slow factory keeps the dialog usable and accepts one request', async ({ page }) => {
  const factory = await startFactory();
  const name = `slow-${testSuffix()}`;
  const dialog = page.getByRole('dialog', { name: 'Add Node Image' });
  const submit = dialog.getByRole('button', { name: 'Add and Download' });
  const link = page.locator('#node-image-link');
  const working = page.locator('#node-image-reading');
  try {
    await loginAsAdmin(page);
    await openTab(page, 'clusters');
    factory.building(true);
    await addFromLink(page, factory.link(), name);
    await expect(working).toContainText('Reading the link');
    await expect(page.locator('#live-polite')).toContainText('Reading the link');
    await expect(submit).toHaveAttribute('aria-disabled', 'true');
    await expect(page.locator('#node-image-link-form')).toHaveAttribute('aria-busy', 'true');
    await expect.poll(factory.linkRequests).toBe(1);
    await submit.click({ force: true });
    await link.press('Enter');
    await expect(working).toContainText('up to 2 minutes');
    await expect(page.locator('#live-polite')).toContainText('up to 2 minutes');
    for (const theme of themes) {
      await setTheme(page, theme);
      await page.waitForFunction(() => document.getAnimations().every((animation) => animation.effect?.getTiming().iterations === Infinity || animation.playState !== 'running'));
      expect(await scan(page), theme).toEqual([]);
    }
    expect(factory.linkRequests()).toBe(1);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.locator('#node-image-modal')).not.toHaveClass(/active/);
    factory.building(false);

    factory.building(true);
    await addFromLink(page, factory.link(), name);
    await expect(working).toBeVisible();
    await expect(submit).toHaveAttribute('aria-disabled', 'true');
    factory.building(false);
    await expect(page.locator('#node-image-modal')).not.toHaveClass(/active/);
    await expect(imageRow(page, name)).toHaveCount(1);
    await expect(imageRow(page, name)).toContainText('Ready');
    await page.getByRole('button', { name: 'Add Node Image' }).click();
    await expect(working).toBeHidden();
    await expect(submit).not.toHaveAttribute('aria-disabled', 'true');
    await expect(link).toBeEditable();
  } finally {
    factory.building(false);
    await factory.close();
  }
});

test('unfinished installs, failed wake-ups and deleted images are explained', async ({ page }) => {
  const factory = await startFactory();
  const suffix = testSuffix();
  const name = `notes-${suffix}`;
  const mac = randomMAC();
  const machines = page.getByRole('dialog', { name: 'Boot Machines into Omni' });
  try {
    await loginAsAdmin(page);
    await api(page, 'POST', 'clients', { mac_address: mac, name: `old-${suffix}`, enabled: true });
    await openTab(page, 'clusters');
    await addFromLink(page, factory.link(), name);
    await expect(imageRow(page, name)).toContainText('Ready');
    await page.route('**/api/clients', async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      const response = await route.fetch();
      const body = await response.json();
      for (const client of body.data || []) if (client.mac_address === mac) client.install_state = 'installing';
      return route.fulfill({ response, json: body });
    });
    await page.route('**/api/node-images/nodes/assign', async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      for (const result of body.data.results) if (result.ok) result.error = 'Assigned, but Wake-on-LAN failed: network is unreachable';
      return route.fulfill({ response, json: body });
    });
    await imageRow(page, name).getByRole('button', { name: 'Boot Machines' }).click();
    const box = machines.getByRole('checkbox', { name: new RegExp(`old-${suffix}.*its last install has not finished`) });
    await expect(box).toBeEnabled();
    await box.check();
    await machines.getByRole('checkbox', { name: /Wake the machines now/ }).check();
    await machines.getByRole('button', { name: 'Boot into Omni' }).click();
    await expect(page.locator('#node-machines-result-title')).toHaveText('Machines ready: 1 · Not woken: 1');
    const chosen = page.locator('#node-machines-results li').filter({ hasText: mac });
    await expect(chosen).toContainText('Boots into Omni next');
    await expect(chosen.locator('.node-caution')).toContainText('Could not wake this machine');
    await expect(chosen.locator('.node-problem')).toHaveCount(0);
    await expect(machines.getByRole('button', { name: 'Try the Refused Ones Again' })).toBeHidden();
    await expectAccessible(page);
    await machines.getByRole('button', { name: 'Done' }).click();
    await page.unrouteAll({ behavior: 'wait' });

    await nodeRow(page, mac).getByRole('button', { name: 'Mark Installed' }).click();
    await expect(nodeRow(page, mac)).toContainText('It starts from its own disk');
    await imageRow(page, name).getByRole('button', { name: 'Delete' }).click();
    await expect(imageRow(page, name)).toHaveCount(0);
    await page.evaluate((address) => (window as any).showClientDetail(address), mac);
    await expect(page.locator('#client-detail-provisioning')).toContainText('The node image has been deleted. This machine starts from its own disk first.');
    await expectAccessible(page);
    await api(page, 'DELETE', `clients?mac=${encodeURIComponent(mac)}`);
  } finally {
    await factory.close();
  }
});

test('a failed download says why and can be started again', async ({ page }) => {
  const factory = await startFactory();
  const noSecrets = watchForSecrets(page, factory.secrets);
  const name = `retry-${testSuffix()}`;
  const row = imageRow(page, name);
  try {
    await loginAsAdmin(page);
    await openTab(page, 'clusters');
    factory.failing(503);
    await addFromLink(page, factory.link(), name);
    await expect(row).toContainText('Failed');
    await expect(row.locator('.node-problem')).not.toBeEmpty();
    await expect(row.getByRole('button', { name: 'Boot Machines' })).toHaveCount(0);
    await expectAccessible(page);
    await noSecrets();
    factory.failing(0);
    await row.getByRole('button', { name: 'Download' }).click();
    await expect(row).toContainText('Ready');

    factory.failing(503);
    await row.getByRole('button', { name: 'Update' }).click();
    await page.fill('#node-image-link', factory.link({ version: 'v1.15.1' }));
    await page.getByRole('button', { name: 'Download Update' }).click();
    await expect(row).toContainText('The previous copy is still in use');
    await expect(row).toContainText('v1.15.0');
    await expect(row.getByRole('button', { name: 'Boot Machines' })).toBeVisible();
    await noSecrets();
  } finally {
    await factory.close();
  }
});

test('a link without a join token gives an image for clusters', async ({ page }) => {
  const factory = await startFactory();
  const name = `plain-${testSuffix()}`;
  try {
    await loginAsAdmin(page);
    await openTab(page, 'clusters');
    await addFromLink(page, factory.link({ arch: 'arm64', token: false }), name);
    await expect(toast(page, 'This link has no join token')).toBeVisible();
    const row = imageRow(page, name);
    await expect(row).toContainText('Ready');
    await expect(row).toContainText('arm64');
    await expect(row).not.toContainText('Joins by itself');
    await expect(row.getByRole('button', { name: 'Boot Machines' })).toHaveCount(0);
    await page.evaluate('showAddClusterModal()');
    await expect(page.locator('#cluster-node-image')).toContainText(name);
  } finally {
    await factory.close();
  }
});

test('other images are still added by version and reference', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clusters');
  await page.getByRole('button', { name: 'Add Node Image' }).click();
  await page.getByRole('tab', { name: 'PXE link' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'Other image' })).toBeFocused();
  await page.selectOption('#node-image-provider', 'talos');
  await expect(page.locator('#node-image-form')).toContainText('Schematic ID');
  await expectAccessible(page);
  const name = `<img src=x onerror=alert(1)> ${testSuffix()}`;
  await page.fill('#node-image-version', 'v1.10.5');
  await page.fill('#node-image-name', name);
  await page.locator('#node-image-form').getByRole('button', { name: 'Add Node Image' }).click();
  const row = imageRow(page, name);
  await expect(row).toContainText('Not downloaded');
  await expect(row).toContainText('Talos Linux');
  await expect(page.locator('#node-images-table img')).toHaveCount(0);
  await row.getByRole('button', { name: 'Delete' }).click();
  await expect(row).toHaveCount(0);
});

test('read-only users see images and machines but cannot change them', async ({ page }) => {
  const factory = await startFactory();
  const noSecrets = watchForSecrets(page, factory.secrets);
  const suffix = testSuffix();
  const name = `seen-${suffix}`;
  const mac = randomMAC();
  try {
    await loginAsAdmin(page);
    await openTab(page, 'clusters');
    await addFromLink(page, factory.link(), name);
    await expect(imageRow(page, name)).toContainText('Ready');
    const image = (await api(page, 'GET', 'node-images')).find((item: any) => item.name === name);
    const { results } = await api(page, 'POST', 'node-images/nodes/assign', { node_image_id: image.id, macs: [mac], reboot: false });
    expect(results).toEqual([{ mac, ok: true }]);
    await page.evaluate(() => localStorage.clear());
    await loginAsViewer(page);
    await openTab(page, 'clusters');
    await expect(imageRow(page, name)).toContainText('Joins by itself: join token included');
    await expect(nodeRow(page, mac)).toContainText('Waiting for network boot');
    await expect(page.locator('#node-images-table .btn:visible, #joining-nodes-table .btn:visible')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add Node Image' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Boot Machines into Omni' })).toHaveCount(0);
    await expectAccessible(page);
    const refused = await page.evaluate(async (mac) => {
      const send = async (path: string, body: unknown) => (await (window as any).authFetch(`/api/${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status;
      return [
        await send('node-images/import', { url: 'http://127.0.0.1:1/pxe/a/v1.15.0/metal-amd64' }),
        await send('node-images/nodes/assign', { node_image_id: 1, macs: [mac], reboot: false }),
        await send('clusters/nodes/reinstall', { mac }),
      ];
    }, mac);
    expect(refused).toEqual([403, 403, 403]);
    await noSecrets();
    await page.evaluate(() => localStorage.clear());
    await loginAsAdmin(page);
  } finally {
    await factory.close();
  }
});

test('the page is translated into every interface language', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'clusters');
  const languages = ['de', 'fr', 'es', 'it', 'nl', 'ru', 'zh-CN'];
  for (const language of languages) {
    await page.selectOption('#lang-select', language);
    const text = await page.evaluate((language) => {
      const translations = new Function('return TRANSLATIONS')();
      const keys = Object.keys(translations['en-GB']).filter((key) => key.startsWith('nodes.'));
      return { missing: keys.filter((key) => !translations[language][key]), title: translations[language]['nodes.machines.title'], empty: translations[language]['nodes.machines.empty'] };
    }, language);
    expect(text.missing).toEqual([]);
    await expect(page.locator('#clusters-tab')).toContainText(text.title);
    await expect(page.locator('#joining-nodes-table')).toContainText(text.empty);
  }
  await page.selectOption('#lang-select', 'en-GB');
});
