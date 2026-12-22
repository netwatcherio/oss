// Documentation screenshots. Not a test: each "test" visits a page, waits for
// it to settle and writes a PNG to docs/images/screenshots/. Run with
// `npm run screenshots` (see playwright.screenshots.config.ts).
import path from 'node:path';
import { test, type Page } from '@playwright/test';
import { env, hasCredentials, missingCredentialsMessage } from './env';

const OUT = path.resolve(__dirname, '../../docs/images/screenshots');
const ws = env.workspaceId;
const agent = env.onlineAgentId;
const probeIds = { ping: env.pingProbeId };

type Theme = 'dark' | 'light';

interface Shot {
  name: string;
  url: string;
  theme?: Theme;
  /** Selector that must be visible before capturing. */
  waitFor?: string;
  /** Extra settle time for charts, maps and WebGL (ms). */
  settle?: number;
  /** Capture the whole page instead of the viewport. */
  fullPage?: boolean;
  /** Capture just this element. */
  element?: string;
  auth?: boolean;
}

const SHOTS: Shot[] = [
  { name: 'workspace-agents', url: `/workspaces/${ws}`, waitFor: '.agents-grid' },
  { name: 'workspace-agents-light', url: `/workspaces/${ws}`, theme: 'light', waitFor: '.agents-grid' },
  { name: 'workspace-matrix', url: `/workspaces/${ws}?view=matrix`, waitFor: 'text=Connectivity Matrix', settle: 2500 },
  { name: 'workspace-network-map', url: `/workspaces/${ws}?view=network`, waitFor: 'svg', settle: 4000 },
  { name: 'workspace-health', url: `/workspaces/${ws}?view=status`, settle: 4000 },
  { name: 'workspace-routes', url: `/workspaces/${ws}?view=routes`, settle: 5000 },
  { name: 'agent-overview', url: `/workspaces/${ws}/agents/${agent}`, waitFor: '[role=tablist]', settle: 2500 },
  { name: 'agent-probes', url: `/workspaces/${ws}/agents/${agent}?tab=probes`, waitFor: '[role=tablist]', settle: 2000 },
  { name: 'agent-dns', url: `/workspaces/${ws}/agents/${agent}?tab=dns`, waitFor: '[role=tablist]', settle: 3000 },
  // The probe page groups every probe type for a target (latency, MTR, …).
  { name: 'probe-ping', url: `/workspaces/${ws}/agents/${agent}/probes/${probeIds.ping}`, waitFor: '.apexcharts-canvas', settle: 4000 },
  { name: 'probe-ping-light', url: `/workspaces/${ws}/agents/${agent}/probes/${probeIds.ping}`, theme: 'light', waitFor: '.apexcharts-canvas', settle: 4000 },
];

async function settle(page: Page, shot: Shot) {
  if (shot.waitFor) await page.locator(shot.waitFor).first().waitFor({ state: 'visible', timeout: 30_000 });
  // Let in-flight API calls land, then give charts/animations time to finish.
  await page.waitForLoadState('networkidle', { timeout: 15_000 }).catch(() => {});
  await page.waitForTimeout(shot.settle ?? 1500);
  // No transient UI in docs images.
  await page.addStyleTag({ content: '.nw-toast-host{display:none!important} *{caret-color:transparent!important}' });
}

test.describe('documentation screenshots', () => {
  test.skip(!hasCredentials, missingCredentialsMessage);

  for (const shot of SHOTS) {
    test(shot.name, async ({ browser }) => {
      const context = await browser.newContext({
        ...(shot.auth === false ? { storageState: { cookies: [], origins: [] } } : {}),
        viewport: { width: 1440, height: 900 },
        colorScheme: shot.theme ?? 'dark',
      });
      const theme = shot.theme ?? 'dark';
      await context.addInitScript(t => localStorage.setItem('netwatcher-theme', t), theme);
      const page = await context.newPage();
      await page.goto(shot.url);
      await settle(page, shot);
      const file = path.join(OUT, `${shot.name}.png`);
      if (shot.element) await page.locator(shot.element).first().screenshot({ path: file });
      else await page.screenshot({ path: file, fullPage: shot.fullPage ?? false });
      await context.close();
    });
  }
});
