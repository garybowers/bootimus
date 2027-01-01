import AxeBuilder from '@axe-core/playwright';
import type { APIRequestContext, Page } from '@playwright/test';
import { credentials, expect, randomMAC, uniqueSuffix } from './helpers';

export type Theme = 'light' | 'dark';

export const themes: Theme[] = ['light', 'dark'];

export const wcagTags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

export const adminTabs = [
  'server', 'images', 'disk-images', 'public-files', 'mirrors', 'autoinstall', 'profiles', 'boot-menu', 'bootloaders',
  'tools', 'clients', 'clusters', 'users', 'audit', 'settings', 'api-reference', 'pxe-debug', 'logs',
];

export const clientSubtabs = ['client-groups', 'san-targets', 'deployment-profiles', 'enrolment-rules'];

export const dialogs: Array<[string, string]> = [
  ['add-client-modal', 'showAddClientModal()'],
  ['edit-client-modal', 'editClient(seed.mac)'],
  ['next-boot-modal', 'showNextBoot(seed.mac)'],
  ['capture-disk-modal', 'showCaptureDiskModal(seed.mac)'],
  ['deploy-disk-modal', "showModal('deploy-disk-modal')"],
  ['inventory-history-modal', "showModal('inventory-history-modal')"],
  ['import-clients-modal', 'showImportClientsModal()'],
  ['bulk-assign-client-group-modal', "showModal('bulk-assign-client-group-modal')"],
  ['add-client-group-modal', 'showAddClientGroupModal()'],
  ['edit-client-group-modal', 'showEditClientGroupModal(seed.clientGroup)'],
  ['san-target-modal', 'showSANTargetModal()'],
  ['deployment-profile-modal', 'showDeploymentProfileModal()'],
  ['install-modal', 'showInstallDialog({ macs: [seed.mac] })'],
  ['enrolment-rule-modal', 'showEnrolmentRuleModal()'],
  ['upload-modal', 'showUploadModal()'],
  ['download-modal', 'showDownloadModal()'],
  ['get-images-modal', 'showGetImagesModal()'],
  ['image-properties-modal', 'showImagePropertiesModal(seed.image)'],
  ['bulk-assign-group-modal', "showModal('bulk-assign-group-modal')"],
  ['add-group-modal', 'showAddGroupModal()'],
  ['edit-group-modal', 'loadGroups().then(() => showEditGroupModal(seed.group))'],
  ['upload-public-file-modal', 'showUploadPublicFileModal()'],
  ['edit-file-modal', "showModal('edit-file-modal')"],
  ['image-files-modal', "showModal('image-files-modal')"],
  ['autoinstall-upload-modal', "showModal('autoinstall-upload-modal')"],
  ['autoinstall-editor-modal', 'showAutoInstallFileEditor(null)'],
  ['autoinstall-preview-modal', "showModal('autoinstall-preview-modal')"],
  ['autoinstall-modal', "showModal('autoinstall-modal')"],
  ['add-custom-tool-modal', "showModal('add-custom-tool-modal')"],
  ['add-profile-modal', "showModal('add-profile-modal')"],
  ['create-bootloader-set-modal', 'showCreateBootloaderSetModal()'],
  ['upload-bootloader-files-modal', "showUploadBootloaderFilesModal('example')"],
  ['add-user-modal', 'showAddUserModal()'],
  ['edit-user-modal', "showModal('edit-user-modal')"],
  ['reset-password-modal', "showModal('reset-password-modal')"],
  ['node-image-modal', 'showAddNodeImageModal()'],
  ['node-machines-modal', 'showNodeMachinesModal()'],
  ['cluster-modal', 'showAddClusterModal()'],
  ['cluster-configs-modal', "showModal('cluster-configs-modal')"],
  ['add-node-modal', "showModal('add-node-modal')"],
  ['menu-preview-modal', 'previewBootMenu(seed.mac)'],
  ['mirror-form-modal', 'showMirrorForm()'],
  ['mirror-setup-modal', "document.getElementById('mirror-setup-title').textContent = 'Client setup'; showModal('mirror-setup-modal')"],
  ['mirror-compare-modal', "document.getElementById('mirror-compare-title').textContent = 'Changes'; showModal('mirror-compare-modal')"],
  ['mirror-pin-modal', `mirrorDetail = { name: 'a', format: 'pacman', channels: [{ name: 'testing' }, { name: 'stable' }], snapshots: [] }; openMirrorPinForm('hold', { packages: [{ name: 'curl', version: '8.1-1' }] }); mirrorDetail = null`],
  ['mirror-location-modal', 'showMirrorLocationForm()'],
  ['mirror-move-modal', "document.getElementById('mirror-move-title').textContent = 'Move example'; showModal('mirror-move-modal')"],
  ['config-import-modal', `configImport = { request: 0 }; showConfigurationOutcome({ result: { applied: false, changes: [{ section: 'clients', key: 'aa:bb:cc:dd:ee:ff', name: 'lab-01', action: 'change', fields: [{ field: 'name', from: 'a', to: 'b' }] }, { section: 'schedules', key: 'Nightly', name: 'Nightly', action: 'add' }, { section: 'images', key: 'a.iso', name: 'a.iso', action: 'delete' }], extra: [{ name: 'a.iso' }], kept: [], notes: [{ code: 'bmc_password', section: 'clients', name: 'lab-01' }] } }); openModal('config-import-modal')`],
  ['about-modal', 'showAbout()'],
];

export type Seed = { mac: string; clientGroup: number; group: number; image: string };

export async function api(page: Page, method: string, path: string, body?: unknown) {
  return page.evaluate(async ({ method, path, body }) => {
    const response = await (window as any).authFetch('/api/' + path, {
      method,
      headers: { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const result = await response.json();
    if (!result.success) throw new Error(`${method} ${path}: ${result.error}`);
    return result.data;
  }, { method, path, body });
}

export async function uploadImage(page: Page, name: string) {
  await page.evaluate(async (name) => {
    const form = new FormData();
    form.append('file', new File([new Uint8Array(4096)], name));
    form.append('description', 'Accessibility check');
    const response = await (window as any).authFetch('/api/images/upload', { method: 'POST', body: form });
    const result = await response.json();
    if (!result.success) throw new Error(result.error);
  }, name);
}

const suffixes: string[] = [];

export function testSuffix() {
  const suffix = uniqueSuffix();
  suffixes.push(suffix);
  return suffix;
}

const collections: Array<[string, (item: any) => string]> = [
  ['enrolment-rules', item => `enrolment-rules?id=${item.id}`],
  ['scheduled-tasks', item => `scheduled-tasks/delete?id=${item.id}`],
  ['deployment-profiles', item => `deployment-profiles?id=${item.id}`],
  ['san-targets', item => `san-targets?id=${item.id}`],
  ['clients', item => `clients?mac=${encodeURIComponent(item.mac_address)}`],
  ['client-groups', item => `client-groups/delete?id=${item.id}`],
  ['groups', item => `groups/delete?id=${item.id}`],
  ['images', item => `images?filename=${encodeURIComponent(item.filename)}&delete_file=true`],
  ['files', item => `files/delete?id=${item.id}`],
  ['tokens', item => `tokens?id=${item.id}`],
  ['clusters', item => `clusters/delete?id=${encodeURIComponent(item.id)}`],
  ['node-images', item => `node-images/delete?id=${encodeURIComponent(item.id)}`],
  ['autoinstall-files', item => `autoinstall-files/delete?distro=${encodeURIComponent(item.distro)}&filename=${encodeURIComponent(item.filename)}`],
];

export async function removeTestData(request: APIRequestContext) {
  if (!suffixes.length) return;
  const login = await (await request.post('/api/login', { data: { username: credentials.adminUser, password: credentials.adminPassword } })).json();
  const headers = { Authorization: `Bearer ${login.token ?? login.data.token}` };
  const ours = (item: any) => suffixes.some(suffix => `${item.name} ${item.filename}`.includes(suffix));
  for (const [path, remove] of collections) {
    const { data } = await (await request.get(`/api/${path}`, { headers })).json();
    for (const item of (data ?? []).filter(ours)) {
      const result = await (await request.delete(`/api/${remove(item)}`, { headers })).json();
      expect(result.success, `${path}: ${result.error}`).toBe(true);
    }
  }
  suffixes.length = 0;
}

export async function seedData(page: Page): Promise<Seed> {
  const suffix = testSuffix();
  const mac = randomMAC();
  const image = `access-${suffix}.iso`;
  await uploadImage(page, image);
  await uploadImage(page, `ubuntu-24.04-${suffix}.iso`);
  const clientGroup = await api(page, 'POST', 'client-groups', { name: `lab-${suffix}`, description: 'Lab', enabled: true });
  await api(page, 'POST', 'groups', { name: `linux-${suffix}`, description: 'Linux', order: 0, enabled: true });
  const groups = await api(page, 'GET', 'groups');
  await api(page, 'POST', 'clients', { mac_address: mac, name: `desk-${suffix}`, description: 'Front desk', enabled: true });
  await api(page, 'PUT', `clients?mac=${encodeURIComponent(mac)}`, { client_group_id: clientGroup.id, ipmi_host: '127.0.0.1' });
  await api(page, 'POST', 'clients', { mac_address: randomMAC(), name: `spare-${suffix}`, enabled: false });
  await api(page, 'POST', 'san-targets', { name: `san-${suffix}`, uri: 'iscsi:10.0.0.5::::iqn.2024-01.lan:disk0' });
  await api(page, 'POST', 'deployment-profiles', { name: `profile-${suffix}`, image_filename: image });
  await api(page, 'POST', 'enrolment-rules', { name: `rule-${suffix}`, priority: 100, enabled: true, mac_prefix: 'aa:bb:cc', client_group_id: clientGroup.id });
  await api(page, 'POST', 'enrolment-rules', { name: `off-${suffix}`, priority: 200, enabled: false, mac_prefix: 'aa:bb:cd', client_group_id: clientGroup.id });
  await api(page, 'POST', 'scheduled-tasks', { name: `wake-${suffix}`, cron_expr: '0 8 * * 1-5', action_type: 'wake', action_param: '', client_group_id: clientGroup.id, enabled: true });
  await api(page, 'POST', 'tokens', { name: `token-${suffix}`, scope: 'read', expires_in_days: 1 });
  await api(page, 'POST', 'autoinstall-files/save', { distro: 'debian', filename: `answers-${suffix}.cfg`, content: 'd-i debian-installer/locale string en_GB\n', force: true });
  await api(page, 'POST', 'clusters', { name: `cluster-${suffix}` });
  await page.evaluate(async (name) => {
    const form = new FormData();
    form.append('file', new File(['hello'], name));
    form.append('description', 'Notes');
    form.append('public', 'true');
    await (window as any).authFetch('/api/files/upload', { method: 'POST', body: form });
  }, `notes-${suffix}.txt`);
  await page.reload();
  await expect(page.locator('#main-app')).toBeVisible();
  return { mac, clientGroup: clientGroup.id, group: groups.find((g: any) => g.name === `linux-${suffix}`).id, image };
}

export async function setTheme(page: Page, theme: Theme) {
  await page.evaluate((theme) => {
    if (document.documentElement.getAttribute('data-theme') !== theme) (window as any).toggleTheme();
  }, theme);
}

export async function openDialog(page: Page, id: string, script: string, seed: Seed) {
  await page.evaluate(({ script, seed }) => new Function('seed', script)(seed), { script, seed });
  await expect(page.locator(`#${id}`)).toHaveClass(/active/);
  await settle(page);
}

export async function closeDialog(page: Page, id: string) {
  await page.evaluate((id) => (window as any).closeModal(id), id);
  await expect(page.locator(`#${id}`)).not.toHaveClass(/active/);
}

export async function settle(page: Page) {
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => Promise.all(
    document.getAnimations().filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished.catch(() => undefined)),
  ));
}

export type Finding = { rule: string; impact: string; targets: string[] };

export async function scan(page: Page, options: { include?: string; exclude?: string[]; tags?: string[] } = {}): Promise<Finding[]> {
  let builder = new AxeBuilder({ page }).withTags(options.tags ?? wcagTags);
  if (options.include) builder = builder.include(options.include);
  for (const selector of options.exclude ?? []) builder = builder.exclude(selector);
  const results = await builder.analyze();
  return results.violations.map(v => ({
    rule: v.id,
    impact: v.impact ?? '',
    targets: v.nodes.map(n => `${n.target.join(' ')} ${(n.any[0] ?? n.all[0] ?? n.none[0])?.message ?? ''}`),
  }));
}
