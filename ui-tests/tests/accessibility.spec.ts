import { expect, loginAsAdmin, loginAsViewer, openClientsSubtab, openTab, test } from './helpers';
import {
  adminTabs, clientSubtabs, closeDialog, dialogs, openDialog, removeTestData, scan, seedData, setTheme, settle, themes, type Finding,
} from './accessibility-helpers';

test.describe.configure({ timeout: 240_000 });
test.afterEach(({ request }) => removeTestData(request));

for (const theme of themes) {
  test(`the login page has no WCAG A or AA violations in the ${theme} theme`, async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('#login-form')).toBeVisible();
    await setTheme(page, theme);
    await settle(page);
    expect(await scan(page)).toEqual([]);
    await page.fill('#login-username', 'nobody');
    await page.fill('#login-password', 'wrong');
    await page.click('#login-submit');
    await expect(page.locator('#login-error')).toBeVisible();
    expect(await scan(page)).toEqual([]);
  });

  for (const role of ['admin', 'viewer']) {
    test(`every page has no WCAG A or AA violations for the ${role} in the ${theme} theme`, async ({ page }) => {
      await loginAsAdmin(page);
      const seed = await seedData(page);
      if (role === 'viewer') {
        await page.evaluate(() => localStorage.clear());
        await loginAsViewer(page);
      }
      await setTheme(page, theme);
      const found: Record<string, Finding[]> = {};
      const check = async (name: string) => {
        await settle(page);
        const violations = await scan(page);
        if (violations.length) found[name] = violations;
      };
      let visited = 0;
      for (const tab of adminTabs) {
        if (!(await page.locator(`.sidebar-nav .nav-item[data-tab="${tab}"]`).isVisible())) continue;
        await openTab(page, tab);
        await check(tab);
        visited++;
      }
      expect(visited).toBeGreaterThan(role === 'admin' ? 15 : 8);
      for (const subtab of clientSubtabs) {
        await openClientsSubtab(page, subtab);
        await check(subtab);
      }
      await openTab(page, 'images');
      await page.locator('#images-tab .subtab[data-subtab="image-groups"]').click();
      await check('image-groups');
      await page.evaluate((mac) => (window as any).showClientDetail(mac), seed.mac);
      await expect(page.locator('#client-detail-header').getByRole('heading').first()).toBeVisible();
      await check('client-detail');
      expect(found).toEqual({});
    });
  }

  test(`every dialog has no WCAG A or AA violations in the ${theme} theme`, async ({ page }) => {
    await loginAsAdmin(page);
    const seed = await seedData(page);
    await setTheme(page, theme);
    const ids = await page.locator('.modal').evaluateAll(els => els.map(el => el.id));
    expect(ids.filter(id => id !== 'console-modal' && !dialogs.some(([known]) => known === id))).toEqual([]);
    const found: Record<string, Finding[]> = {};
    const unnamed: string[] = [];
    for (const [id, script] of dialogs) {
      await openDialog(page, id, script, seed);
      if (!(await page.locator(`#${id}`).getByRole('dialog', { name: /\S/ }).count())) unnamed.push(id);
      const violations = await scan(page);
      if (violations.length) found[id] = violations;
      await closeDialog(page, id);
    }
    expect.soft(unnamed, 'dialogs without a role and a name').toEqual([]);
    expect(found).toEqual({});
  });
}
