import { randomBytes } from 'node:crypto';
import { createServer, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, type Page } from '@playwright/test';

type Factory = {
  link: (options?: { version?: string; arch?: string; token?: boolean; suffix?: string }) => string;
  secrets: string[];
  hold: (held: boolean) => void;
  building: (value: boolean) => void;
  linkRequests: () => number;
  abandonedRequests: () => number;
  failing: (status: number) => void;
  close: () => Promise<void>;
};

const kernel = Buffer.alloc(8192, 'k');
const initramfs = Buffer.alloc(16384, 'i');

export async function startFactory(): Promise<Factory> {
  const joining = randomBytes(32).toString('hex');
  const plain = randomBytes(32).toString('hex');
  const token = `join${randomBytes(20).toString('hex')}`;
  let held = false;
  let failure = 0;
  let building = false;
  let linkRequests = 0;
  let abandonedRequests = 0;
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
      res.on('close', () => {
        if (!res.writableEnded) abandonedRequests++;
      });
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
    abandonedRequests: () => abandonedRequests,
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

export const imageRow = (page: Page, name: string) => page.locator('#node-images-table tbody tr').filter({ hasText: name });
export const nodeRow = (page: Page, mac: string) => page.locator('#joining-nodes-table tbody tr').filter({ hasText: mac });
export const refreshMachines = (page: Page) => page.locator('#clusters-tab .card').filter({ has: page.locator('#joining-nodes-table') }).getByRole('button', { name: 'Refresh' }).click();
export const networkBoot = (mac: string) => fetch(`http://127.0.0.1:${process.env.BOOTIMUS_UI_HTTP_PORT || '18080'}/menu.ipxe?mac=${mac}`).then((res) => res.text());

export async function addFromLink(page: Page, link: string, name: string) {
  await page.getByRole('button', { name: 'Add Node Image' }).click();
  const dialog = page.getByRole('dialog', { name: 'Add Node Image' });
  await expect(dialog.getByLabel('PXE link', { exact: true }).and(page.locator('input'))).toBeFocused();
  await page.fill('#node-image-link', link);
  await page.fill('#node-image-link-name', name);
  await dialog.getByRole('button', { name: 'Add and Download' }).click();
}
