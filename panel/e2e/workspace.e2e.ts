import { test, expect } from './fixtures';
import { env } from './env';

const wsPath = `/workspaces/${env.workspaceId}`;

test.describe('workspaces list', () => {
  test('shows the seeded workspace and navigates into it', async ({ page }) => {
    await page.goto('/workspaces');
    const card = page.getByRole('link', { name: new RegExp(env.workspaceName) });
    await expect(card).toBeVisible();
    await card.click();
    await expect(page).toHaveURL(new RegExp(`${wsPath}$`));
    await expect(page.getByText('Total Agents', { exact: false }).first()).toBeVisible();
  });
});

test.describe('workspace page', () => {
  test('shows agent stats', async ({ page }) => {
    await page.goto(wsPath);
    await expect(page.getByText(/total agents/i).first()).toBeVisible();
    await expect(page.getByText(/online/i).first()).toBeVisible();
    await expect(page.getByText(/offline/i).first()).toBeVisible();
  });

  test('agent cards say how their targets are doing, from one workspace-wide request', async ({ page }) => {
    const calls: string[] = [];
    page.on('request', r => { if (r.url().includes('/connectivity-matrix')) calls.push(r.url()); });
    await page.goto(wsPath);
    const health = page.getByTestId('agent-target-health');
    // Only the reporting agent gets a line; the never-connected one does not.
    await expect(health).toHaveCount(1);
    await expect(health).toContainText(/targets? healthy|needs? attention|no results|No targets/);
    expect(calls.length).toBe(1);
  });

  test('view toggle reflects state via aria-pressed and persists in the URL', async ({ page }) => {
    await page.goto(wsPath);
    const group = page.getByRole('group', { name: 'Workspace view' });
    const grid = group.getByRole('button', { name: 'Agents', exact: true });
    const matrix = group.getByRole('button', { name: /Connectivity matrix/ });
    await expect(grid).toHaveAttribute('aria-pressed', 'true');
    await expect(matrix).toHaveAttribute('aria-pressed', 'false');

    const what = page.getByTestId('view-description');
    await expect(what).toContainText('Every agent in this workspace');

    await matrix.click();
    await expect(page).toHaveURL(/[?&]view=matrix/);
    await expect(what).toContainText('Rows are agents, columns are targets');
    await expect(matrix).toHaveAttribute('aria-pressed', 'true');
    await expect(grid).toHaveAttribute('aria-pressed', 'false');

    await page.reload();
    await expect(page).toHaveURL(/[?&]view=matrix/);
    await expect(page.getByRole('group', { name: 'Workspace view' }).getByRole('button', { name: /Connectivity matrix/ }))
      .toHaveAttribute('aria-pressed', 'true');
  });

  test('filter bar only shows in the grid view', async ({ page }) => {
    await page.goto(wsPath);
    const search = page.getByRole('searchbox', { name: 'Search agents' });
    await expect(search).toBeVisible();
    await page.getByRole('group', { name: 'Workspace view' }).getByRole('button', { name: /Connectivity matrix/ }).click();
    await expect(search).toBeHidden();
    await page.getByRole('group', { name: 'Workspace view' }).getByRole('button', { name: 'Agents', exact: true }).click();
    await expect(search).toBeVisible();
  });

  test('search ?q= filters the grid and "Clear filters" resets it', async ({ page }) => {
    await page.goto(`${wsPath}?q=Mac`);
    const search = page.getByRole('searchbox', { name: 'Search agents' });
    await expect(search).toHaveValue('Mac');
    await expect(page.getByText('Local Mac Agent').first()).toBeVisible();
    await expect(page.getByText('Remote Agent (offline)')).toHaveCount(0);

    await search.fill('zz-no-such-agent');
    await expect(page).toHaveURL(/[?&]q=zz-no-such-agent/);
    await expect(page.getByText('No agents match')).toBeVisible();

    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(search).toHaveValue('');
    await expect(page).not.toHaveURL(/[?&]q=/);
    await expect(page.getByText('Local Mac Agent').first()).toBeVisible();
    await expect(page.getByText('Remote Agent (offline)').first()).toBeVisible();
  });

  test('Offline stat card filters the grid via ?status=offline and toggles off', async ({ page }) => {
    await page.goto(wsPath);
    const offline = page.locator('button[aria-pressed]').filter({ hasText: /offline/i }).first();
    await expect(offline).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByText('Local Mac Agent').first()).toBeVisible();

    await offline.click();
    await expect(page).toHaveURL(/[?&]status=offline/);
    await expect(offline).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByText('Remote Agent (offline)').first()).toBeVisible();
    await expect(page.getByText('Local Mac Agent')).toHaveCount(0);

    await offline.click();
    await expect(page).not.toHaveURL(/[?&]status=/);
    await expect(offline).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByText('Local Mac Agent').first()).toBeVisible();
  });

  test.describe(() => {
    // Workspace.vue logs the handled 404 with console.error; that's expected here.
    test.use({ allowConsoleErrors: [/Failed to load workspace/] });

    test('unknown workspace shows a recoverable error state', async ({ page }) => {
      await page.goto('/workspaces/999');
      const error = page.getByTestId('state-error');
      await expect(error).toBeVisible();
      await expect(error.getByText("Couldn't load this workspace")).toBeVisible();
      await expect(error.getByRole('button', { name: /Try again/ })).toBeVisible();
    });
  });
});
