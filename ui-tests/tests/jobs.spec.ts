import { createServer, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { Page } from '@playwright/test';
import { scan, setTheme, settle, themes } from './accessibility-helpers';
import { expect, loginAsAdmin, loginAsViewer, openTab, test, uniqueSuffix } from './helpers';

const image = 'first half, second half';

type Origin = { url: string; finish: () => void; failing: (fails: boolean) => void; close: () => Promise<void> };

async function startOrigin(): Promise<Origin> {
  let waiting: ServerResponse[] = [];
  let fails = false;
  const server: Server = createServer((req, res) => {
    if (fails) {
      res.statusCode = 503;
      res.end();
      return;
    }
    if (!req.url?.endsWith('.iso')) {
      res.statusCode = 404;
      res.end();
      return;
    }
    res.setHeader('Content-Length', image.length);
    res.write(image.slice(0, 11));
    waiting.push(res);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    finish: () => {
      waiting.forEach((res) => res.end(image.slice(11)));
      waiting = [];
    },
    failing: (value) => {
      fails = value;
    },
    close: () =>
      new Promise((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      }),
  };
}

const jobsButton = (page: Page) => page.locator('#jobs-button');
const panel = (page: Page) => page.getByRole('region', { name: 'Jobs' });
const job = (page: Page, name: string) => panel(page).getByRole('listitem').filter({ hasText: name });
const toast = (page: Page, text: string) => page.locator('#notification-container .notification').filter({ hasText: text });

async function openGetImages(page: Page) {
  await openTab(page, 'images');
  await page.evaluate('showGetImagesModal()');
  await expect(page.locator('#get-images-modal')).toHaveClass(/active/);
  return page.locator('.get-iso-row').first();
}

async function downloadFromURL(page: Page, url: string) {
  await openTab(page, 'images');
  await page.evaluate('showDownloadModal()');
  await page.fill('#download-form input[name="url"]', url);
  await page.getByRole('button', { name: 'Start Download' }).click();
}

async function clearJobs(page: Page) {
  await page.evaluate(`(async () => {
    const list = (await (await authFetch('/api/jobs')).json()).data;
    for (const item of list.filter(jobActive)) await authFetch('/api/jobs/cancel?id=' + item.id, { method: 'POST' });
    await authFetch('/api/jobs/clear', { method: 'POST' });
  })()`);
}

test('a download carries on while the user moves around and reloads', async ({ page }) => {
  const origin = await startOrigin();
  const name = `walk-${uniqueSuffix()}.iso`;
  try {
    await loginAsAdmin(page);
    let row = await openGetImages(page);
    await expect(page.locator('#get-images-modal')).toContainText('Downloads carry on in the background');
    await row.locator('.get-iso-url').fill(`${origin.url}/${name}`);
    await row.getByRole('button', { name: /^Download/ }).click();
    await expect(row.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '47');
    await expect(row.getByRole('button', { name: /^Cancel/ })).toBeVisible();
    await page.evaluate("closeModal('get-images-modal')");

    await openTab(page, 'settings');
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs, 1 running or waiting');
    await page.reload();
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs, 1 running or waiting');
    await jobsButton(page).click();
    await expect(panel(page)).toContainText('Jobs carry on when you leave this page');
    await expect(job(page, name)).toContainText('Running');
    await expect(job(page, name)).toContainText('47%');
    await jobsButton(page).click();

    row = await openGetImages(page);
    await row.locator('.get-iso-url').fill(`${origin.url}/${name}`);
    await expect(row.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '47');
    expect(await page.evaluate(`images.some(image => image.filename === '${name}')`)).toBe(false);

    origin.finish();
    await expect(toast(page, `Image download finished: ${name}`)).toBeVisible();
    await expect(row).toContainText('Already in your library');
    await expect(row.getByRole('button')).toHaveCount(0);
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs');
    await page.evaluate("closeModal('get-images-modal')");
    await expect(page.locator('#images-table')).toContainText(name.replace('.iso', ''));

    await downloadFromURL(page, `${origin.url}/${name}`);
    await expect(toast(page, `${name} is already in your library.`)).toBeVisible();
    await clearJobs(page);
  } finally {
    await origin.close();
  }
});

test('a finished job is announced on the next visit, once', async ({ page }) => {
  const origin = await startOrigin();
  const name = `away-${uniqueSuffix()}.iso`;
  try {
    await loginAsAdmin(page);
    await downloadFromURL(page, `${origin.url}/${name}`);
    await expect(page.locator('#download-modal')).not.toHaveClass(/active/);
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs, 1 running or waiting');
    const token = await page.evaluate('getToken()');
    const address = new URL(page.url()).origin;
    await page.goto('about:blank');
    origin.finish();
    await expect
      .poll(async () => {
        const answer = await page.request.get(`${address}/api/downloads/progress?filename=${name}`, { headers: { Authorization: `Bearer ${token}` } });
        return (await answer.json()).data.status;
      })
      .toBe('completed');
    await page.goto(address);
    await expect(toast(page, `Image download finished: ${name}`)).toBeVisible();
    await page.reload();
    await expect(jobsButton(page)).toBeVisible();
    await jobsButton(page).click();
    await expect(job(page, name)).toContainText('Finished');
    await expect(toast(page, `Image download finished: ${name}`)).toHaveCount(0);
    await clearJobs(page);
  } finally {
    await origin.close();
  }
});

test('failed jobs ask for attention and can be retried, cancelled and removed', async ({ page }) => {
  const origin = await startOrigin();
  const name = `fail-${uniqueSuffix()}.iso`;
  try {
    await loginAsAdmin(page);
    origin.failing(true);
    await downloadFromURL(page, `${origin.url}/${name}`);
    await expect(toast(page, `Image download failed: ${name}. HTTP 503`)).toBeVisible();
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs, 1 need attention');
    await jobsButton(page).click();
    await expect(jobsButton(page)).toHaveAccessibleName('Jobs');
    await expect(toast(page, `failed: ${name}`)).toHaveCount(0);
    await expect(job(page, name)).toContainText('HTTP 503');
    origin.failing(false);
    await job(page, name).getByRole('button', { name: `Retry: ${name}` }).click();
    await expect(job(page, name)).toContainText('Running');
    await expect(job(page, name).getByRole('button', { name: `Cancel: ${name}` })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(job(page, name)).toContainText('Cancelled');
    await expect(job(page, name).getByRole('button', { name: `Retry: ${name}` })).toBeFocused();
    await job(page, name).getByRole('button', { name: `Remove: ${name}` }).click();
    await expect(job(page, name)).toHaveCount(0);
  } finally {
    await origin.close();
  }
});

test('the job list works from the keyboard and on a narrow screen', async ({ page }) => {
  const origin = await startOrigin();
  const name = `a-rather-long-image-name-that-needs-to-wrap-${uniqueSuffix()}.iso`;
  try {
    await page.setViewportSize({ width: 320, height: 640 });
    await loginAsAdmin(page);
    await jobsButton(page).focus();
    await page.keyboard.press('Enter');
    await expect(jobsButton(page)).toHaveAttribute('aria-expanded', 'true');
    await expect(panel(page)).toBeVisible();
    await page.evaluate(`startImageDownload({ url: '${origin.url}/${name}' })`);
    await expect(job(page, name)).toContainText('47%');
    const box = (await panel(page).boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(320);
    expect(await panel(page).evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
    const cancel = job(page, name).getByRole('button', { name: `Cancel: ${name}` });
    await cancel.focus();
    await page.evaluate('refreshJobs()');
    await expect(cancel).toBeFocused();
    const target = (await cancel.boundingBox())!;
    expect(Math.min(target.width, target.height)).toBeGreaterThanOrEqual(24);
    await page.keyboard.press('Escape');
    await expect(panel(page)).toBeHidden();
    await expect(jobsButton(page)).toBeFocused();
    await clearJobs(page);
  } finally {
    await origin.close();
  }
});

test('notices never cover the job list or its button', async ({ page }) => {
  await loginAsAdmin(page);
  await page.evaluate("showNotification('ubuntu-26.04-desktop-amd64.iso could not be cancelled', 'error')");
  const notice = page.locator('#notification-container .notification');
  await expect(notice).toHaveClass(/show/);
  await jobsButton(page).click();
  for (const width of [1280, 1000, 800, 320]) {
    await page.setViewportSize({ width, height: 800 });
    for (const target of [jobsButton(page), panel(page)]) {
      await expect.poll(async () => {
        const [a, b] = [(await notice.boundingBox())!, (await target.boundingBox())!];
        return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
      }, `covered at ${width}px`).toBe(false);
    }
  }
});

for (const theme of themes) {
  test(`jobs in every state have no WCAG A or AA violations in the ${theme} theme`, async ({ page }) => {
    await loginAsAdmin(page);
    await openGetImages(page);
    const names = await page.locator('.get-iso-url').evaluateAll((inputs) => inputs.map((input) => (input as HTMLInputElement).value.split('/').pop()!));
    const states = ['running', 'queued', 'failed', 'interrupted', 'cancelled'];
    const finished = new Date().toISOString();
    const list = states.map((state, i) => ({
      id: String(i + 1), kind: 'image_download', target: names[i], title: names[i], source: 'example.com', state, stage: 'downloading',
      bytes_done: 5e8, bytes_total: 1e9, bytes_per_second: 1e7, percent: 50, created_at: finished, error: state === 'failed' ? 'HTTP 503: Service Unavailable' : '',
      ...(i < 2 ? { can_cancel: true } : { can_retry: true, finished_at: finished }),
    }));
    list.push({ ...list[0], id: 'mirror:debian:1', kind: 'mirror_move', target: 'debian', title: 'debian', stage: 'moving', bytes_total: 0 });
    list.push({ ...list[2], id: '9', kind: 'tool_download', title: 'GParted Live', state: 'succeeded', error: '' });
    await page.route('**/api/jobs', (route) => route.fulfill({ json: { success: true, data: list } }));
    await setTheme(page, theme);
    await page.evaluate('refreshJobs()');
    await expect(page.locator('.get-iso-row').first().getByRole('progressbar')).toHaveAttribute('aria-valuenow', '50');
    await settle(page);
    expect(await scan(page)).toEqual([]);
    await page.evaluate("closeModal('get-images-modal')");
    await jobsButton(page).click();
    await expect(panel(page).getByRole('listitem')).toHaveCount(7);
    await settle(page);
    expect(await scan(page)).toEqual([]);
  });
}

test('viewers see jobs but cannot change them', async ({ page, browser }) => {
  const origin = await startOrigin();
  const name = `<img src=x onerror=window.injected=1>${uniqueSuffix()}.iso`;
  const other = await browser.newContext();
  try {
    await loginAsAdmin(page);
    const status = await page.evaluate(
      `authFetch('/api/images/download', { method: 'POST', body: ${JSON.stringify(JSON.stringify({ url: `${origin.url}/x.iso`, filename: name }))} }).then(res => res.status)`,
    );
    expect(status).toBe(202);
    const viewer = await other.newPage();
    await loginAsViewer(viewer);
    await jobsButton(viewer).click();
    await expect(job(viewer, name)).toContainText('Running');
    await expect(job(viewer, name).getByRole('button')).toHaveCount(0);
    await expect(viewer.locator('#jobs-clear')).toBeHidden();
    expect(await viewer.evaluate('window.injected')).toBeUndefined();
    await clearJobs(page);
  } finally {
    await other.close();
    await origin.close();
  }
});

test('leaving during an upload asks first', async ({ page }) => {
  await loginAsAdmin(page);
  await openTab(page, 'images');
  await page.route('**/api/images/upload', () => {});
  await page.evaluate('showUploadModal()');
  await expect(page.locator('#upload-modal')).toContainText('keep this page open until the upload has finished');
  await page.setInputFiles('#file-input', { name: 'slow.iso', mimeType: 'application/octet-stream', buffer: Buffer.from('x') });
  await page.locator('#upload-form button[type="submit"]').click();
  await expect(page.locator('#images-table')).toContainText('slow');
  const asked = page.waitForEvent('dialog');
  page.reload().catch(() => {});
  expect((await asked).type()).toBe('beforeunload');
});

test('every job text is translated', async ({ page }) => {
  await loginAsAdmin(page);
  const missing = await page.evaluate(`Object.keys(TRANSLATIONS).flatMap(language => Object.keys(JOB_TRANSLATIONS).filter(key => !TRANSLATIONS[language][key]).map(key => language + ' ' + key))`);
  expect(missing).toEqual([]);
  await page.selectOption('#lang-select', 'de');
  await jobsButton(page).click();
  await expect(page.locator('#jobs-heading')).toHaveText('Aufgaben');
  await expect(jobsButton(page)).toHaveAccessibleName(/^Aufgaben/);
});
