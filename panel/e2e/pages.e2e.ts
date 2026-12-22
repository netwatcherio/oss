import { test, expect } from './fixtures';
import { env } from './env';

// Smoke checks: pages load and render their content without page errors
// (the auto errorGuard fixture fails the test on any).
test.describe('page smoke', () => {
  test('members page loads', async ({ page }) => {
    await page.goto(`/workspaces/${env.workspaceId}/members`);
    await expect(page.getByText('Members', { exact: true }).first()).toBeVisible();
    await expect(page.getByText(new RegExp(`member.* in ${env.workspaceName}`))).toBeVisible();
    const members = page.getByRole('table');
    await expect(members.getByRole('columnheader', { name: 'Role' })).toBeVisible();
    // The seeded user owns the workspace.
    await expect(members.getByRole('row').filter({ hasText: 'OWNER' })).toHaveCount(1);
  });

  test('profile page loads', async ({ page }) => {
    await page.goto('/profile');
    await expect(page.getByText('Profile', { exact: true }).first()).toBeVisible();
    await expect(page.getByText(env.email).first()).toBeVisible();
  });
});
