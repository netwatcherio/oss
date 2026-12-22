import { test, expect, trackFailedRequests } from './fixtures';
import { env } from './env';

test.describe('probe page', () => {
  test('PING probe renders its title and latency chart without failed API calls', async ({ page }) => {
    test.setTimeout(90_000);
    // /lookup/oui returns 503 when no OUI database is configured — environmental.
    const failures = trackFailedRequests(page, /\/workspaces\//, [/\/lookup\/oui/]);

    await page.goto(`/workspaces/${env.workspaceId}/agents/${env.onlineAgentId}/probes/${env.pingProbeId}`);
    await expect(page.getByText(env.pingProbeTarget, { exact: true }).first()).toBeVisible({ timeout: 30_000 });
    // Latency card (header "Latency (...)") with a rendered chart.
    const latencyCard = page.locator('.card').filter({ has: page.getByRole('heading', { name: /Latency/ }) }).first();
    await expect(latencyCard).toBeVisible({ timeout: 45_000 });
    await expect(latencyCard.locator('canvas, svg').first()).toBeVisible({ timeout: 45_000 });

    await page.waitForLoadState('networkidle').catch(() => {});
    expect(failures, 'failed /workspaces/* requests').toEqual([]);
  });
});
