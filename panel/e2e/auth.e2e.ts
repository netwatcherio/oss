import { test, expect } from './fixtures';
import { env, SESSION_KEY } from './env';

// Auth flows start logged out.
test.use({ storageState: { cookies: [], origins: [] } });

test.describe('auth', () => {
  test('login page renders', async ({ page }) => {
    await page.goto('/auth/login');
    await expect(page.getByText('Login', { exact: true }).first()).toBeVisible();
    await expect(page.getByLabel('Email')).toBeVisible();
    await expect(page.getByLabel('Password')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Login' })).toBeEnabled();
  });

  test('unauthenticated visit redirects to login', async ({ page }) => {
    await page.goto(`/workspaces/${env.workspaceId}`);
    await expect(page).toHaveURL(/\/auth\/login/);
  });

  test('wrong password shows an error and stays on login', async ({ page }) => {
    await page.goto('/auth/login');
    await page.getByLabel('Email').fill(env.email);
    await page.getByLabel('Password').fill(`${env.password}-wrong`);
    await page.getByRole('button', { name: 'Login' }).click();
    await expect(page.getByText(/Incorrect Email\/Password/)).toBeVisible();
    await expect(page).toHaveURL(/\/auth\/login/);
    expect(await page.evaluate((k) => localStorage.getItem(k), SESSION_KEY)).toBeNull();
  });

  test('login lands on workspaces, logout returns to login', async ({ page }) => {
    await page.goto('/auth/login');
    await page.getByLabel('Email').fill(env.email);
    await page.getByLabel('Password').fill(env.password);
    await page.getByRole('button', { name: 'Login' }).click();
    await expect(page).toHaveURL(/\/workspaces\/?$/);
    await expect(page.getByText(env.workspaceName).first()).toBeVisible();

    // User menu (Bootstrap dropdown) → Logout.
    await page.locator('.user-menu-btn').click();
    await page.getByRole('button', { name: 'Logout' }).first().click();
    await expect(page).toHaveURL(/\/auth\/login/);
    expect(await page.evaluate((k) => localStorage.getItem(k), SESSION_KEY)).toBeNull();

    // Protected pages bounce back to login once the session is gone.
    await page.goto('/workspaces');
    await expect(page).toHaveURL(/\/auth\/login/);
  });
});
