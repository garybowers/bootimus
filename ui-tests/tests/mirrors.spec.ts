import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Page } from '@playwright/test';
import { scan, setTheme, settle, themes } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, test, uniqueSuffix } from './helpers';

type Upstream = { url: string; publish: (packages: Record<string, string>) => void; close: () => Promise<void> };

async function startUpstream(): Promise<Upstream> {
  let files: Record<string, string> = {};
  const server: Server = createServer((req, res) => {
    const body = files[req.url || ''];
    res.statusCode = body === undefined ? 404 : 200;
    res.end(body);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const sha256 = (text: string) => createHash('sha256').update(text).digest('hex');
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    publish: (packages) => {
      files = {};
      const index = Object.entries(packages)
        .map(([name, version]) => {
          const body = `${name} ${version}`;
          files[`/${name}_${version}.deb`] = body;
          return `Package: ${name}\nVersion: ${version}\nArchitecture: amd64\nFilename: ./${name}_${version}.deb\nSize: ${body.length}\nSHA256: ${sha256(body)}\n`;
        })
        .join('\n');
      files['/Packages'] = index;
      files['/Release'] = `Date: Sat, 26 Dec 2026 10:00:00 UTC\nSHA256:\n ${sha256(index)} ${index.length} Packages\n`;
    },
    close: () => new Promise((resolve) => server.close(() => resolve())),
  };
}

async function expectAccessible(page: Page) {
  for (const theme of themes) {
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page), theme).toEqual([]);
  }
}

test('a mirror can be added, synced, held back, promoted, rolled back and removed', async ({ page }) => {
  const upstream = await startUpstream();
  const name = `own-${uniqueSuffix()}`;
  const channel = (row: string) => page.locator('#mirror-channels tbody tr').filter({ has: page.locator('strong', { hasText: row }) });
  const sync = async (snapshots: number) => {
    await page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Sync Now' }).click();
    await expect(page.locator('#mirror-snapshots tbody tr')).toHaveCount(snapshots);
    await expect(page.locator('#mirror-facts')).toContainText('Synced');
  };
  try {
    upstream.publish({ alpha: '1.0', beta: '1.0' });
    await loginAsAdmin(page);
    await openTab(page, 'mirrors');
    await page.getByRole('button', { name: 'Add Mirror' }).click();
    await page.selectOption('#mirror-preset', 'custom');
    await page.fill('#mirror-name', name);
    await page.selectOption('#mirror-format', 'apt');
    await page.fill('#mirror-upstreams', upstream.url);
    await page.fill('#mirror-repositories', './');
    await page.fill('#mirror-architectures', 'amd64');
    await page.fill('#mirror-min_free_gb', '0');
    await page.getByRole('button', { name: 'Check Size' }).click();
    await expect(page.locator('#mirror-form-result')).toContainText('2 packages');
    await page.locator('#mirror-form button[type="submit"]').click();
    await expect(page.locator('#mirror-detail-title')).toHaveText(name);
    await expect(page.locator('#mirror-detail-title')).toBeFocused();
    await expect(page.locator('#mirror-facts')).toContainText('Never synced');
    await expect(page.locator('#mirror-facts')).toContainText('Manual only');

    await sync(1);
    await expect(channel('testing').locator('td').nth(1)).toHaveText(/^#\d+$/);
    await expect(channel('stable')).toContainText('empty');
    await channel('stable').getByRole('button', { name: 'Promote' }).click();
    await expect(channel('stable')).not.toContainText('empty');

    upstream.publish({ alpha: '2.0', gamma: '1.0' });
    await sync(2);
    await expect(channel('stable')).toContainText('Behind');
    await expect(channel('testing')).not.toContainText('Behind');
    await expectAccessible(page);
    await channel('stable').getByRole('button', { name: 'Compare with Latest' }).click();
    await expect(page.locator('#mirror-compare-summary')).toHaveText('1 updated, 1 added, 1 removed');
    await page.fill('#mirror-compare-filter', 'alp');
    await expect(page.locator('#mirror-compare-table tbody tr')).toHaveCount(1);
    await expect(page.locator('#mirror-compare-table')).toContainText('2.0');
    await expectAccessible(page);
    await page.locator('#mirror-compare-modal .modal-close').click();

    await channel('stable').getByRole('button', { name: 'Promote' }).click();
    await expect(channel('stable')).not.toContainText('Behind');
    await channel('stable').getByRole('button', { name: 'Roll Back' }).click();
    await expect(channel('stable')).toContainText('Behind');

    await channel('stable').getByRole('button', { name: 'Machine Setup' }).click();
    await expect(page.locator('#mirror-setup-files')).toContainText(`/mirror/${name}/stable`);
    await expectAccessible(page);
    await page.locator('#mirror-setup-modal .modal-close').click();

    await page.fill('#mirror-channel-form input[name="channel"]', 'canary');
    await page.getByRole('button', { name: 'Add Channel' }).click();
    await channel('canary').locator('.mirror-follow').check();
    await expect(channel('canary').locator('td').nth(1)).toHaveText(/^#\d+$/);
    await channel('canary').getByRole('button', { name: 'Delete' }).click();
    await expect(channel('canary')).toHaveCount(0);

    await page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Edit' }).click();
    await expect(page.locator('#mirror-upstreams')).toHaveValue(upstream.url);
    await page.selectOption('#mirror-schedule-kind', 'custom');
    await page.fill('#mirror-schedule', 'not a schedule');
    await page.locator('#mirror-form button[type="submit"]').click();
    await expect(page.locator('#mirror-form-result .alert-error')).toBeVisible();
    await page.selectOption('#mirror-schedule-kind', 'weekly');
    await page.locator('#mirror-form button[type="submit"]').click();
    await expect(page.locator('#mirror-facts')).toContainText('Every Monday at 03:00');

    await page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Remove' }).click();
    await expect(page.locator('#mirrors-list-view')).toBeVisible();
    await expect(page.locator('#mirrors-table')).not.toContainText(name);
  } finally {
    await upstream.close();
  }
});

test('presets fill the form without syncing, and preset files load', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'mirrors');
  await page.getByRole('button', { name: 'Add Mirror' }).click();
  for (const preset of ['arch', 'debian-13', 'ubuntu-24.04', 'fedora-44']) {
    await page.selectOption('#mirror-preset', preset);
    await expect(page.locator('#mirror-name')).toHaveValue(preset);
    await expect(page.locator('#mirror-upstreams')).toHaveValue(/^https?:\/\//);
    await expect(page.locator('#mirror-schedule-kind')).toHaveValue('manual');
    await expect(page.locator('#mirror-preset-notes')).toContainText('GB');
  }
  await page.setInputFiles('#mirror-import', {
    name: 'preset.json',
    mimeType: 'application/json',
    buffer: Buffer.from(JSON.stringify({ id: 'my-distro', format: 'pacman', upstreams: ['https://packages.example.org'], repositories: ['extra'], architectures: ['aarch64'] })),
  });
  await expect(page.locator('#mirror-preset')).toHaveValue('custom');
  await expect(page.locator('#mirror-name')).toHaveValue('my-distro');
  await expect(page.locator('#mirror-format')).toHaveValue('pacman');
  await expect(page.locator('#mirror-architectures')).toHaveValue('aarch64');
  await expect(page.locator('#mirror-components')).toBeHidden();
});

test('a custom distro profile can publish mirror presets', async ({ page }) => {
  const id = `distro-${uniqueSuffix()}`;
  await loginAsAdmin(page);
  await openTab(page, 'profiles');
  await page.getByRole('button', { name: 'Add Custom Profile' }).click();
  const form = page.locator('#add-profile-modal form');
  await form.locator('input[name="profile_id"]').fill(id);
  await form.locator('input[name="display_name"]').fill(id);
  await form.locator('input[name="family"]').fill('debian');
  await form.locator('input[name="filename_patterns"]').fill(id);
  await form.locator('textarea[name="package_mirrors"]').fill(JSON.stringify({ id: `${id}-repo`, name: 'Own repository', format: 'apt', upstreams: ['https://packages.example.org'], repositories: ['stable'], components: ['main'], architectures: ['amd64'] }));
  await form.locator('button[type="submit"]').click();
  await expect(page.locator('#add-profile-modal')).toBeHidden();
  await openTab(page, 'mirrors');
  await page.getByRole('button', { name: 'Add Mirror' }).click();
  await page.selectOption('#mirror-preset', `${id}-repo`);
  await expect(page.locator('#mirror-upstreams')).toHaveValue('https://packages.example.org');
});

test('a read-only user can look at mirrors but not change them', async ({ page }) => {
  await loginAsViewer(page);
  await openTab(page, 'mirrors');
  await expect(page.getByRole('button', { name: 'Refresh' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add Mirror' })).toBeHidden();
  await expect(page.locator('#mirrors-table').getByRole('button', { name: 'Sync Now' })).toBeHidden();
});
