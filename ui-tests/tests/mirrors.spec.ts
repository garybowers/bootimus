import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Page } from '@playwright/test';
import { scan, setTheme, settle, themes } from './accessibility-helpers';
import { mkdtemp, readdir, rename, rm } from 'node:fs/promises';
import { gzipSync } from 'node:zlib';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { expect, loginAsAdmin, loginAsViewer, openTab, test, uniqueSuffix } from './helpers';

type PacmanPackage = { name: string; version: string; needs?: string; offers?: string };
type Upstream = { url: string; publish: (packages: Record<string, string>) => void; publishPacman: (packages: PacmanPackage[]) => void; close: () => Promise<void> };

function archive(files: Record<string, string>) {
  const blocks: Buffer[] = [];
  for (const [name, text] of Object.entries(files)) {
    const body = Buffer.from(text);
    const header = Buffer.alloc(512);
    header.write(name, 0);
    header.write('0000644\0', 100);
    header.write('0000000\0', 108);
    header.write('0000000\0', 116);
    header.write(`${body.length.toString(8).padStart(11, '0')}\0`, 124);
    header.write('00000000000\0', 136);
    header.write('        0', 148);
    header.write('ustar\x0000', 257);
    header.write(`${header.reduce((sum, byte) => sum + byte, 0).toString(8).padStart(6, '0')}\0 `, 148);
    blocks.push(header, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  return gzipSync(Buffer.concat([...blocks, Buffer.alloc(1024)]));
}

async function startUpstream(): Promise<Upstream> {
  let files: Record<string, string | Buffer> = {};
  const server: Server = createServer((req, res) => {
    const body = files[req.url || ''];
    res.statusCode = body === undefined ? 404 : 200;
    res.end(body);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const sha256 = (text: string | Buffer) => createHash('sha256').update(text).digest('hex');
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
    publishPacman: (packages) => {
      files = {};
      const index: Record<string, string> = {};
      for (const { name, version, needs, offers } of packages) {
        const filename = `${name}-${version}-x86_64.pkg.tar.gz`;
        const body = archive({ '.PKGINFO': `pkgname = ${name}\npkgver = ${version}\narch = x86_64\n` });
        files[`/core/os/x86_64/${filename}`] = body;
        const fields = { FILENAME: filename, NAME: name, VERSION: version, ARCH: 'x86_64', CSIZE: String(body.length), SHA256SUM: sha256(body), DEPENDS: needs, PROVIDES: offers };
        index[`${name}-${version}/desc`] = Object.entries(fields).filter(([, value]) => value).map(([key, value]) => `%${key}%\n${value}\n`).join('\n');
      }
      files['/core/os/x86_64/core.db'] = archive(index);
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
    await expect(page.locator('#mirror-approval')).toHaveValue('automatic');
    await expect(page.locator('#mirror-archive')).toBeHidden();
    await page.selectOption('#mirror-approval', 'manual');
    await page.getByRole('button', { name: 'Check Size' }).click();
    await expect(page.locator('#mirror-form-result')).toContainText('2 packages');
    await page.locator('#mirror-form button[type="submit"]').click();
    await expect(page.locator('#mirror-detail-title')).toHaveText(name);
    await expect(page.locator('#mirror-detail-title')).toBeFocused();
    await expect(page.locator('#mirror-facts')).toContainText('Never synced');
    await expect(page.locator('#mirror-facts')).toContainText('Manual only');
    const guide = page.locator('#mirror-guide');
    await expect(guide).toContainText('Next step: download the packages');
    await expect(guide.getByRole('button', { name: 'Sync Now' })).toBeVisible();
    await channel('stable').getByRole('button', { name: 'Machine Setup' }).click();
    await expect(page.locator('#mirror-setup-warning')).toContainText('until the first sync finishes');
    await page.locator('#mirror-setup-modal .modal-close').click();

    await sync(1);
    await expect(guide).toContainText('Channels that are still empty: stable.');
    await expect(guide.getByRole('button')).toHaveText([/^Promote #\d+ to stable$/, 'Release Updates Automatically']);
    await expectAccessible(page);
    await channel('stable').getByRole('button', { name: 'Machine Setup' }).click();
    await expect(page.locator('#mirror-setup-warning')).toContainText('until you promote a snapshot to this channel');
    await expectAccessible(page);
    await page.locator('#mirror-setup-modal .modal-close').click();
    await page.getByRole('button', { name: 'All mirrors' }).click();
    const listed = page.locator('#mirrors-table tbody tr').filter({ hasText: name });
    await expect(listed).toContainText('Needs promoting');
    await expectAccessible(page);
    await listed.getByRole('button', { name: 'Manage' }).click();
    await expect(channel('testing').locator('td').nth(1)).toHaveText(/^#\d+$/);
    await expect(channel('stable')).toContainText('empty');
    await guide.getByRole('button', { name: /^Promote #\d+ to stable$/ }).click();
    await expect(channel('stable')).not.toContainText('empty');
    await expect(guide).toBeEmpty();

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
    await expect(page.locator('#mirror-setup-warning')).toBeEmpty();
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

test('a mirror can be stored on another disk, moved, and survives the disk going missing', async ({ page }) => {
  const upstream = await startUpstream();
  const folder = await mkdtemp(join(tmpdir(), 'bootimus-mirrors-'));
  const disk = join(folder, 'disk');
  const suffix = uniqueSuffix();
  const location = `disk-${suffix}`;
  const name = `moved-${suffix}`;
  const row = page.locator('#mirror-locations tbody tr').filter({ hasText: location });
  const form = page.locator('#mirror-location-form');
  try {
    upstream.publish({ alpha: '1.0' });
    await loginAsAdmin(page);
    await openTab(page, 'mirrors');
    await expect(page.locator('#mirror-locations tbody tr').first()).toContainText('Default');

    await page.getByRole('button', { name: 'Add Storage Location' }).click();
    await form.getByLabel('Name').fill(location);
    await form.getByLabel('Folder', { exact: true }).fill(join(folder, 'missing', 'disk'));
    await form.getByRole('button', { name: 'Save' }).click();
    await expect(form.getByRole('alert')).toContainText('does not exist');
    await form.getByLabel('Folder', { exact: true }).fill(disk);
    await form.getByRole('button', { name: 'Save' }).click();
    await expect(row).toContainText(disk);
    await expect(row).toContainText(/[\d.,]+ [MGT]B of [\d.,]+ [MGT]B/);
    await page.selectOption('#lang-select', 'de');
    await expect(page.locator('#mirror-locations thead')).toContainText('Ordner');
    await expect(row).toContainText(' von ');
    await page.selectOption('#lang-select', 'en-GB');
    await expectAccessible(page);

    await page.getByRole('button', { name: 'Add Mirror' }).click();
    await page.selectOption('#mirror-preset', 'custom');
    await page.fill('#mirror-name', name);
    await page.selectOption('#mirror-location', location);
    await page.selectOption('#mirror-format', 'apt');
    await page.fill('#mirror-upstreams', upstream.url);
    await page.fill('#mirror-repositories', './');
    await page.fill('#mirror-architectures', 'amd64');
    await page.fill('#mirror-min_free_gb', '0');
    await page.locator('#mirror-form button[type="submit"]').click();
    const facts = page.locator('#mirror-facts');
    const buttons = page.locator('#mirror-detail-buttons');
    await expect(facts).toContainText(location);
    await expect(facts).toContainText('0 B');
    await buttons.getByRole('button', { name: 'Sync Now' }).click();
    await expect(page.locator('#mirror-snapshots tbody tr')).toHaveCount(1);
    await expect(facts).toContainText('Synced');
    expect(await readdir(join(disk, name))).toContain('pool');

    await rename(disk, `${disk}-away`);
    await buttons.getByRole('button', { name: 'Sync Now' }).click();
    await expect(page.locator('#mirror-status')).toContainText('Check that the disk is mounted');
    await expect(facts).toContainText('Not available');
    await expectAccessible(page);
    await rename(`${disk}-away`, disk);

    await page.getByRole('button', { name: 'All mirrors' }).click();
    await expect(row).toContainText(name);
    await expect(row.getByRole('button', { name: 'Remove' })).toHaveCount(0);
    await page.locator('#mirrors-table').getByRole('button', { name, exact: true }).click();
    await buttons.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(page.locator('#mirror-move-title')).toHaveText(`Move ${name}`);
    await expectAccessible(page);
    await page.getByLabel('Move to').selectOption('default');
    await page.locator('#mirror-move-form').getByRole('button', { name: 'Move' }).click();
    await expect(facts).toContainText('Default');
    await expect(facts).toContainText('Synced');
    await expect(buttons.getByRole('button', { name: 'Sync Now' })).toBeVisible();

    await buttons.getByRole('button', { name: 'Remove' }).click();
    await expect(page.locator('#mirrors-list-view')).toBeVisible();
    await row.getByRole('button', { name: 'Remove' }).click();
    await expect(row).toHaveCount(0);
    expect(await readdir(disk)).toEqual([]);
  } finally {
    await upstream.close();
    await rm(folder, { recursive: true, force: true });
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

test('a channel can follow new snapshots before the first sync, and a mirror that is off says so', async ({ page }) => {
  const upstream = await startUpstream();
  const name = `early-${uniqueSuffix()}`;
  const guide = page.locator('#mirror-guide');
  const stable = page.locator('#mirror-channels tbody tr').filter({ has: page.locator('strong', { hasText: 'stable' }) });
  const turn = async (on: boolean) => {
    await page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Edit' }).click();
    await page.locator('#mirror-enabled').setChecked(on);
    await page.locator('#mirror-form button[type="submit"]').click();
  };
  try {
    upstream.publish({ alpha: '1.0' });
    await loginAsAdmin(page);
    await page.evaluate(
      ([name, url]) => (window as any).mirrorAPI('', { method: 'POST', query: { approval: 'manual' }, body: { name, format: 'apt', enabled: true, upstreams: [url], repositories: ['./'], architectures: ['amd64'], parallel: 2, keep_snapshots: 4, min_free_gb: 0 } }),
      [name, upstream.url],
    );
    await openTab(page, 'mirrors');
    await page.locator('#mirrors-table').getByRole('button', { name, exact: true }).click();
    const saved = page.waitForResponse((response) => response.url().includes('/api/mirrors/channels'));
    await stable.locator('.mirror-follow').click();
    expect((await saved).status()).toBe(200);
    await expect(stable.locator('.mirror-follow')).toBeChecked();
    await guide.getByRole('button', { name: 'Sync Now' }).click();
    await expect(stable.locator('td').nth(1)).toHaveText(/^#\d+$/);
    await expect(guide).toBeEmpty();
    await turn(false);
    await expect(guide).toContainText('This mirror is turned off');
    await turn(true);
    await expect(guide).toBeEmpty();
    await page.evaluate((name) => (window as any).mirrorAPI('', { method: 'DELETE', query: { name } }), name);
  } finally {
    await upstream.close();
  }
});

test('a read-only user can look at mirrors but not change them', async ({ page }) => {
  await loginAsViewer(page);
  await openTab(page, 'mirrors');
  await expect(page.getByRole('button', { name: 'Refresh' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add Mirror' })).toBeHidden();
  await expect(page.locator('#mirrors-table').getByRole('button', { name: 'Sync Now' })).toBeHidden();
});

test('single packages can be held at a version or approved with what they need', async ({ page }) => {
  const upstream = await startUpstream();
  const name = `vetted-${uniqueSuffix()}`;
  const release = (n: number) => [
    { name: 'bash', version: `${n}-1` },
    { name: 'curl', version: `${n}-1`, needs: `libssl.so=${n}-64` },
    { name: 'openssl', version: `${n}-1`, offers: `libssl.so=${n}-64` },
    { name: 'wget', version: `1-${n}`, needs: `libssl.so=${n}-64` },
  ];
  const stable = page.locator('#mirror-channels tbody tr').filter({ has: page.locator('strong', { hasText: 'stable' }) });
  const pins = page.locator('#mirror-pins tbody tr');
  const dialog = page.locator('#mirror-pin-modal');
  const sync = async (snapshots: number) => {
    await page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Sync Now' }).click();
    await expect(page.locator('#mirror-snapshots tbody tr')).toHaveCount(snapshots);
    await expect(page.locator('#mirror-detail-buttons').getByRole('button', { name: 'Sync Now' })).toBeVisible();
  };
  try {
    upstream.publishPacman(release(1));
    await loginAsAdmin(page);
    await page.evaluate(
      ([name, url]) => (window as any).mirrorAPI('', { method: 'POST', query: { approval: 'manual' }, body: { name, format: 'pacman', enabled: true, upstreams: [url], repositories: ['core'], architectures: ['x86_64'], parallel: 2, keep_snapshots: 4, min_free_gb: 0 } }),
      [name, upstream.url],
    );
    await openTab(page, 'mirrors');
    await page.locator('#mirrors-table').getByRole('button', { name, exact: true }).click();
    await expect(page.locator('#mirror-pins')).toContainText('No packages are held or approved');
    await expect(page.locator('#mirror-pins-add')).toBeDisabled();
    await sync(1);
    await page.locator('#mirror-guide').getByRole('button', { name: /^Promote/ }).click();
    await expect(page.locator('#mirror-guide')).toBeEmpty();
    upstream.publishPacman(release(2));
    await sync(2);

    await stable.getByRole('button', { name: 'Compare with Latest' }).click();
    const approve = page.locator('#mirror-compare-approve');
    await expect(approve).toBeDisabled();
    await page.fill('#mirror-compare-filter', 'curl');
    await page.getByLabel('Approve curl').check();
    await page.fill('#mirror-compare-filter', '');
    await expect(page.getByLabel('Approve curl')).toBeChecked();
    await expect(approve).toHaveText('Approve Selected (1)');
    await expectAccessible(page);
    await approve.click();
    await expect(page.locator('#mirror-pin-title')).toHaveText('Approve packages for stable');
    await expect(dialog.getByLabel('Note')).toBeFocused();
    await dialog.getByLabel('Note').fill('Tested by QA');
    await dialog.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(page.locator('#mirror-pin-result')).toContainText('curl 2-1 needs libssl.so=2-64, which the channel does not have');
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Add What They Need' }).click();
    await expect(page.locator('#mirror-pin-packages li strong')).toHaveText(['curl', 'openssl', 'wget']);
    await expect(dialog.getByRole('button', { name: 'Go Ahead Anyway' })).toBeHidden();
    await dialog.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.locator('#mirror-compare-modal')).toBeHidden();
    await expect(pins).toHaveCount(3);
    await expect(pins.first()).toContainText('Tested by QA');
    await expect(pins.first()).toContainText('Approved');

    await page.getByRole('button', { name: 'Hold Packages' }).click();
    await expect(dialog.getByLabel('Find a package')).toBeFocused();
    await dialog.getByLabel('Find a package').fill('bas');
    await dialog.getByRole('button', { name: 'bash', exact: true }).click();
    const version = dialog.getByLabel('Version of bash');
    await expect(version).toHaveValue('1-1');
    await expect(version.locator('option')).toHaveText([/^2-1 \(#\d+, now in testing\)$/, /^1-1 \(#\d+, now in stable\)$/]);
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Hold', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(pins).toHaveCount(5);
    const held = pins.filter({ hasText: 'bash' });
    await expect(held).toHaveCount(2);
    await expect(held.first()).toContainText('Held');
    await expectAccessible(page);

    await page.getByRole('button', { name: 'Hold Packages' }).click();
    await dialog.getByLabel('Find a package').fill('openssl');
    await dialog.getByRole('button', { name: 'openssl', exact: true }).click();
    await dialog.getByLabel('Version of openssl').selectOption('2-1');
    await dialog.getByLabel('stable').uncheck();
    await dialog.getByRole('button', { name: 'Hold', exact: true }).click();
    await expect(dialog).toBeHidden();
    upstream.publishPacman(release(3));
    await sync(3);
    const guide = page.locator('#mirror-guide');
    await expect(guide).toContainText('The testing channel did not move to the newest snapshot');
    await expect(guide).toContainText('curl, wget');
    await expectAccessible(page);
    await guide.getByRole('button', { name: 'Move testing Anyway' }).click();
    await expect(guide).toBeEmpty();
    for (const pkg of ['bash', 'openssl']) {
      const row = pins.filter({ hasText: pkg }).filter({ hasText: 'testing' });
      await row.getByRole('button', { name: 'Stop Holding' }).click();
      await expect(row).toHaveCount(0);
    }
    await page.selectOption('#lang-select', 'ru');
    await expect(page.locator('#mirror-pins thead')).toContainText('Новейшая');
    await page.selectOption('#lang-select', 'en-GB');
    await page.evaluate((name) => (window as any).mirrorAPI('', { method: 'DELETE', query: { name } }), name);
  } finally {
    await upstream.close();
  }
});
