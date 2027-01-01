import { credentials, expect, loginAsAdmin, test } from './helpers';

test('login page renders and signs the admin in', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('#login-form')).toBeVisible();
  await expect(page.locator('#login-username')).toBeVisible();
  await expect(page.locator('#login-password')).toBeVisible();
  await loginAsAdmin(page);
  await expect(page.locator('#current-username')).toHaveText(credentials.adminUser);
});

test('wrong password shows an error', async ({ page }) => {
  await page.goto('/');
  await page.fill('#login-username', credentials.adminUser);
  await page.fill('#login-password', 'definitely-not-the-password');
  await page.click('#login-submit');
  await expect(page.locator('#login-error')).toBeVisible();
  await expect(page.locator('#login-error')).toContainText('Invalid username or password');
  await expect(page.locator('#main-app')).toBeHidden();
});

test('logout returns to the login page', async ({ page }) => {
  await loginAsAdmin(page);
  await page.locator('.user-profile-button').click();
  await page.locator('#user-profile-dropdown button', { hasText: 'Logout' }).click();
  await expect(page.locator('#login-screen')).toBeVisible();
  await expect(page.locator('#login-form')).toBeVisible();
});

test('a sign-in link only works after single sign-on was started here', async ({ page }) => {
  await loginAsAdmin(page);
  const token = await page.evaluate(() => localStorage.getItem('bootimus_token'));
  expect(token).toBeTruthy();
  await page.evaluate(() => localStorage.clear());
  await page.route('**/api/auth-info', route => route.fulfill({
    json: { success: true, data: [{ id: 'local', name: 'Local' }, { id: 'oidc', name: 'SSO', type: 'redirect', url: '/api/oidc/login' }] },
  }));
  await page.route('**/api/oidc/login', route => route.fulfill({ status: 302, headers: { location: `/#oidc_token=${token}` } }));

  await page.goto('about:blank');
  await page.goto(`/#oidc_token=${token}`);
  await expect(page.locator('#login-error')).toContainText('not started in this browser');
  await expect(page.locator('#main-app')).toBeHidden();

  await page.getByRole('link', { name: 'Sign in with SSO' }).click();
  await expect(page.locator('#main-app')).toBeVisible();
  await expect(page.locator('#current-username')).toHaveText(credentials.adminUser);
});
