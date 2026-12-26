import { test, expect } from './fixtures';
import { env } from './env';

const agentPath = (id: number) => `/workspaces/${env.workspaceId}/agents/${id}`;

test.describe('agent page', () => {
  test('summarises what the agent sees, with a link per target', async ({ page }) => {
    await page.goto(agentPath(env.onlineAgentId));
    const verdict = page.getByTestId('verdict-banner');
    await expect(verdict).toContainText(/targets? (is|are) healthy|needs? attention|Waiting for the first results/, { timeout: 30_000 });
    const chip = verdict.getByRole('link', { name: new RegExp(env.pingProbeTarget.replace(/\./g, '\\.')) });
    await expect(chip).toBeVisible();
    await chip.click();
    await expect(page).toHaveURL(/\/probes\/\d+/);
  });

  test('tabs are an accessible, URL-backed tablist', async ({ page }) => {
    await page.goto(agentPath(env.onlineAgentId));
    const tablist = page.getByRole('tablist', { name: 'Agent sections' });
    await expect(tablist).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Overview/ })).toHaveAttribute('aria-selected', 'true');

    const probes = tablist.getByRole('tab', { name: /Probes/ });
    await probes.click();
    await expect(page).toHaveURL(/[?&]tab=probes/);
    await expect(probes).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#agent-panel-probes')).toBeVisible();

    await probes.press('ArrowRight');
    const system = tablist.getByRole('tab', { name: /System/ });
    await expect(system).toHaveAttribute('aria-selected', 'true');
    await expect(system).toBeFocused();
    await expect(page).toHaveURL(/[?&]tab=system/);

    await page.reload();
    await expect(page.getByRole('tablist', { name: 'Agent sections' }).getByRole('tab', { name: /System/ }))
      .toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('#agent-panel-system')).toBeVisible();
  });

  test.describe(() => {
    // Agent.vue still requests system/network info for an uninitialized agent
    // and console.errors the expected 404s.
    test.use({ allowConsoleErrors: [/Failed to load (system|network) info/] });

    test('never-connected agent shows its setup state instead of tabs', async ({ page }) => {
      await page.goto(agentPath(env.uninitializedAgentId));
      await expect(page.getByText('Agent Not Initialized')).toBeVisible();
      await expect(page.getByText('Bootstrap PIN')).toBeVisible();
      await expect(page.getByRole('tablist', { name: 'Agent sections' })).toHaveCount(0);
    });
  });
});
