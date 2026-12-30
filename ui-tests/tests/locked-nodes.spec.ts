import { api, removeTestData, testSuffix } from './accessibility-helpers';
import { expect, loginAsAdmin, openTab, randomMAC, test } from './helpers';
import { addFromLink, imageRow, networkBoot, nodeRow, refreshMachines, startFactory } from './node-image-helpers';

test.use({ ignoreHTTPSErrors: true });

test('a chosen machine boots its image behind a locked menu', async ({ page, request, baseURL }) => {
  test.skip(!baseURL?.startsWith('https:'), 'Boot passwords need the HTTPS admin listener');
  const factory = await startFactory();
  const name = `locked-${testSuffix()}`;
  const mac = randomMAC();
  await loginAsAdmin(page);
  const theme = await api(page, 'GET', 'theme');
  try {
    await openTab(page, 'clusters');
    await addFromLink(page, factory.link(), name);
    await expect(imageRow(page, name)).toContainText('Ready');
    const image = (await api(page, 'GET', 'node-images')).find((item: any) => item.name === name);
    await api(page, 'POST', 'node-images/nodes/assign', { node_image_id: image.id, macs: [mac], reboot: false });
    await api(page, 'PUT', 'theme', { ...theme, boot_password: 'locked-test' });
    expect(await networkBoot(randomMAC())).toContain('Enter network-boot menu');
    const script = await networkBoot(mac);
    expect(script).toContain(factory.secrets[0]);
    expect(script).not.toContain('Enter network-boot menu');
    for (const [, url] of script.matchAll(/^(?:kernel|initrd) (\S+)/gm)) await fetch(url).then((res) => res.arrayBuffer());
    const next = await networkBoot(mac);
    expect(next).toContain('Enter network-boot menu');
    expect(next).not.toContain(factory.secrets[0]);
    expect(next).toMatch(/choose selected/);
    await refreshMachines(page);
    await expect(nodeRow(page, mac)).toContainText('Installed');
  } finally {
    await api(page, 'PUT', 'theme', { ...theme, boot_password: '' });
    await api(page, 'POST', 'clusters/nodes/unassign', { mac }).catch(() => undefined);
    await api(page, 'DELETE', `clients?mac=${encodeURIComponent(mac)}`).catch(() => undefined);
    await removeTestData(request);
    await factory.close();
  }
});
