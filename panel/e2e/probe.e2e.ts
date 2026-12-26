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

    // The page answers "is this path OK?" in words, and labels its numbers.
    const verdict = page.getByTestId('verdict-banner');
    await expect(verdict).toContainText(env.pingProbeTarget);
    await expect(verdict).toContainText(/Healthy|Degraded|Critical/);
    await expect(latencyCard.getByTestId('metric-tile').filter({ hasText: 'Packet loss' })).toContainText('%');
    await expect(latencyCard.getByRole('button', { name: 'About Jitter' })).toBeVisible();

    await page.waitForLoadState('networkidle').catch(() => {});
    expect(failures, 'failed /workspaces/* requests').toEqual([]);
  });

  const pageOf = (id: number) => `/workspaces/${env.workspaceId}/agents/${env.onlineAgentId}/probes/${id}`;
  const dataOf = (id: number) => new RegExp(`/probe-data/probes/${id}/data`);

  for (const [type, id, title] of [['DNS', env.dnsProbeId, 'DNS lookups'], ['HTTP', env.httpProbeId, 'HTTP checks']] as const) {
    test(`${type} probe shows its latest result, chart and checks`, async ({ page }) => {
      const failures = trackFailedRequests(page, /\/workspaces\//, [/\/lookup\/oui/]);
      await page.goto(pageOf(id));
      const section = page.getByTestId(`service-${type}-${id}`);
      await expect(section.getByRole('heading', { name: title })).toBeVisible();
      // Either real results or a clear reason why there are none, never a blank page.
      const results = section.getByText('Latest result');
      await expect(results.or(section.getByText('No results in this time range'))).toBeVisible();
      if (await results.isVisible()) {
        await expect(section.getByTestId('verdict-banner')).toContainText(/Healthy|Degraded|Critical/);
        await expect(section.locator('.svc-chart svg').first()).toBeVisible();
        await section.getByRole('button', { name: /^Details for/ }).first().click();
        await expect(section.locator('.svc-facts')).toBeVisible();
      }
      expect(failures, 'failed /workspaces/* requests').toEqual([]);
    });
  }

  test('HTTP probe marks failures, filters them and titles the page by host', async ({ page }) => {
    const now = Date.now();
    await page.route(dataOf(env.httpProbeId), (route) => {
      const data = Array.from({ length: 30 }, (_, i) => ({
        id: 0, probe_id: env.httpProbeId, agent_id: env.onlineAgentId, type: 'HTTP',
        created_at: new Date(now - i * 60_000).toISOString(),
        payload: i === 3
          ? { url: 'https://example.com', error: 'connection refused', total_ms: 12 }
          : { url: 'https://example.com', status_code: 200, status_text: '200 OK', total_ms: 80 + i },
      }));
      return route.fulfill({ json: { data, total: data.length } });
    });
    await page.goto(pageOf(env.httpProbeId));
    const section = page.getByTestId(`service-HTTP-${env.httpProbeId}`);
    await expect(section.getByText('1 of 30 failed')).toBeVisible();
    // Working now, one failure in 30: still healthy, but the failure is stated.
    await expect(section.getByTestId('verdict-banner')).toContainText('example.com is responding normally');
    await expect(section.getByTestId('verdict-banner')).toContainText('1 of 30 checks in this period failed');
    await expect(section.getByText('96.7%', { exact: true })).toBeVisible();
    await section.getByLabel(/Only problems \(1\)/).check();
    await expect(section.locator('tbody tr')).toHaveCount(1);
    await expect(section.locator('tbody')).toContainText('connection refused');
    await expect(page.getByText('example.com', { exact: true }).first()).toBeVisible();
  });

  test('DNS probe explains an empty range and recovers from a failed load', async ({ page }) => {
    let fail = true;
    await page.route(dataOf(env.dnsProbeId), (route) =>
      fail ? route.fulfill({ status: 500, json: { error: 'x' } }) : route.fulfill({ json: { data: [], total: 0 } }));
    await page.goto(pageOf(env.dnsProbeId));
    const section = page.getByTestId(`service-DNS-${env.dnsProbeId}`);
    await expect(section.getByText("Couldn't load the results")).toBeVisible();
    fail = false;
    await section.getByRole('button', { name: 'Try again' }).click();
    await expect(section.getByText('No results in this time range')).toBeVisible();
  });

  test('changing the time range reloads DNS results', async ({ page }) => {
    const asked: string[] = [];
    await page.route(dataOf(env.dnsProbeId), (route) => {
      asked.push(new URL(route.request().url()).searchParams.get('from') ?? '');
      return route.continue();
    });
    await page.goto(pageOf(env.dnsProbeId));
    await expect(page.getByTestId(`service-DNS-${env.dnsProbeId}`)).toBeVisible();
    await page.locator('.dp__input').click();
    await page.getByText('Last 24 Hours', { exact: true }).click();
    await page.locator('.dp__action_select').click();
    await expect.poll(() => new Set(asked).size).toBeGreaterThan(1);
    await expect(page.getByTestId(`service-DNS-${env.dnsProbeId}`)).toBeVisible();
    const span = Date.now() - new Date(asked.at(-1)!).getTime();
    expect(Math.round(span / 3_600_000)).toBe(24);
  });
});
