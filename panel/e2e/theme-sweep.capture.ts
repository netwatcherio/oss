// Theme sweep: full-page captures of every page in light and dark mode, for
// reviewing UI/UX changes side by side. Run it before and after any UI work.
// Not a test and not committed output: images go to
// e2e/theme-sweep/<label>/ (gitignored).
//
//   SWEEP_LABEL=before npm run screenshots:themes
//   … make changes …
//   SWEEP_LABEL=after npm run screenshots:themes
//   SWEEP_LABEL=after-mobile SWEEP_VIEWPORT=mobile npm run screenshots:themes
//
// Page groups:
//   app    – signed in as E2E_EMAIL
//   auth   – signed out (login, register, reset, …)
//   shared – public share-link pages; a link is created for the run and revoked after
//   admin  – site admin pages; skipped unless E2E_EMAIL has role SITE_ADMIN
//
// Routes left out need data the seed doesn't have (a second member, a saved
// report). Add them here when the dev data grows: every route in
// src/router/index.ts should appear below or in that note.
import fs from 'node:fs';
import path from 'node:path';
import { test, request, type APIRequestContext } from '@playwright/test';
import { env, hasCredentials, missingCredentialsMessage } from './env';

// SWEEP_VIEWPORT=mobile captures at phone width (touch, mobile layout)
// instead of the 1440 desktop default.
const MOBILE = process.env.SWEEP_VIEWPORT === 'mobile';
const VIEWPORT = MOBILE
  ? { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true }
  : { viewport: { width: 1440, height: 900 } };

const OUT = path.resolve(__dirname, 'theme-sweep', process.env.SWEEP_LABEL || 'latest');
const ws = env.workspaceId;
const a = `/workspaces/${ws}/agents/${env.onlineAgentId}`;
const a2 = `/workspaces/${ws}/agents/${env.uninitializedAgentId}`;
const probe = (id: number | string) => `${a}/probes/${id}`;
const MTR = process.env.E2E_MTR_PROBE_ID || 2;
const DNS = env.dnsProbeId;
const HTTP = env.httpProbeId;

type Group = 'app' | 'auth' | 'shared' | 'admin';
type Page = { name: string; url: string; settle?: number; group?: Group };

const PAGES: Page[] = [
  // Workspaces
  { name: 'workspaces', url: '/workspaces' },
  { name: 'workspace-new', url: '/workspaces/new' },
  { name: 'workspace-grid', url: `/workspaces/${ws}` },
  { name: 'workspace-matrix', url: `/workspaces/${ws}?view=matrix`, settle: 2500 },
  { name: 'workspace-network', url: `/workspaces/${ws}?view=network`, settle: 4000 },
  { name: 'workspace-health', url: `/workspaces/${ws}?view=status`, settle: 4000 },

  { name: 'workspace-routes', url: `/workspaces/${ws}?view=routes`, settle: 4000 },

  { name: 'workspace-mesh', url: `/workspaces/${ws}?view=mesh`, settle: 4000 },
  { name: 'workspace-edit', url: `/workspaces/${ws}/edit` },
  { name: 'workspace-delete', url: `/workspaces/${ws}/delete` },
  { name: 'members', url: `/workspaces/${ws}/members` },
  { name: 'members-invite', url: `/workspaces/${ws}/members/invite` },
  { name: 'reports', url: `/workspaces/${ws}/reports` },
  { name: 'report-new', url: `/workspaces/${ws}/reports/new` },
  { name: 'workspace-voice-report', url: `/workspaces/${ws}/reports/voice`, settle: 4000 },
  { name: 'alerts', url: '/workspaces/alerts', settle: 2000 },
  // Agents
  { name: 'agent-new', url: `/workspaces/${ws}/agents/new` },
  { name: 'agent-overview', url: a, settle: 2500 },
  { name: 'agent-probes', url: `${a}?tab=probes`, settle: 2000 },
  { name: 'agent-system', url: `${a}?tab=system`, settle: 2000 },
  { name: 'agent-dns', url: `${a}?tab=dns`, settle: 3000 },
  { name: 'agent-web', url: `${a}?tab=web`, settle: 3000 },
  { name: 'agent-uninitialized', url: a2, settle: 2000 },
  { name: 'agent-setup', url: `${a2}/setup` },
  { name: 'agent-voice-report', url: `${a}/voice-report`, settle: 4000 },
  { name: 'agent-speedtests', url: `${a}/speedtests`, settle: 2500 },
  { name: 'agent-speedtest-new', url: `${a}/speedtests/new` },
  { name: 'agent-edit', url: `${a}/edit` },
  { name: 'agent-deactivate', url: `${a}/deactivate` },
  { name: 'agent-delete', url: `${a}/delete` },
  // Probes
  { name: 'probe-new', url: `${a}/probes/new` },
  { name: 'probes-edit', url: `${a}/probes/edit`, settle: 2000 },
  { name: 'probe-ping', url: probe(env.pingProbeId), settle: 4000 },
  { name: 'probe-mtr', url: probe(MTR), settle: 4000 },
  { name: 'probe-dns', url: probe(DNS), settle: 4000 },
  { name: 'probe-http', url: probe(HTTP), settle: 4000 },
  { name: 'probe-voice-report', url: `${probe(env.pingProbeId)}/voice-report`, settle: 4000 },
  { name: 'probe-delete', url: `${probe(env.pingProbeId)}/delete` },
  // Account and tools
  { name: 'profile', url: '/profile' },
  { name: 'lookup', url: '/lookup?q=1.1.1.1', settle: 3000 },
  { name: 'forbidden', url: '/403' },
  { name: 'not-found', url: '/this-page-does-not-exist' },
  // Signed out
  { group: 'auth', name: 'auth-login', url: '/auth/login' },
  { group: 'auth', name: 'auth-register', url: '/auth/register' },
  { group: 'auth', name: 'auth-reset', url: '/auth/reset' },
  { group: 'auth', name: 'auth-reset-complete', url: '/auth/reset/sweep-dummy-token' },
  { group: 'auth', name: 'auth-verify-email', url: '/auth/verify-email/sweep-dummy-token', settle: 2500 },
  { group: 'auth', name: 'auth-verify-required', url: '/auth/verify-required' },
  { group: 'auth', name: 'auth-invite', url: '/invite/sweep-dummy-token', settle: 2500 },
  // Public share links ({token} is filled in at run time)
  { group: 'shared', name: 'shared-agent', url: '/shared/{token}', settle: 3000 },
  { group: 'shared', name: 'shared-probe', url: `/shared/{token}/probe/${env.pingProbeId}`, settle: 4000 },
  { group: 'shared', name: 'shared-probe-dns', url: `/shared/{token}/probe/${DNS}`, settle: 4000 },
  { group: 'shared', name: 'shared-probe-http', url: `/shared/{token}/probe/${HTTP}`, settle: 4000 },
  { group: 'shared', name: 'shared-dns', url: '/shared/{token}/dns', settle: 3000 },
  // Site admin
  { group: 'admin', name: 'admin-dashboard', url: '/admin', settle: 2000 },
  { group: 'admin', name: 'admin-users', url: '/admin/users' },
  { group: 'admin', name: 'admin-workspaces', url: '/admin/workspaces' },
  { group: 'admin', name: 'admin-workspace-detail', url: `/admin/workspaces/${ws}` },
  { group: 'admin', name: 'admin-agents', url: '/admin/agents' },
  { group: 'admin', name: 'admin-global-agents', url: '/admin/global-agents' },
  { group: 'admin', name: 'admin-voice-thresholds', url: '/admin/voice-thresholds' },
  { group: 'admin', name: 'admin-system', url: '/admin/system', settle: 2000 },
];

// index.html next to the shots: every captured page, light and dark side by
// side, in PAGES order. Open it in a browser to review the run.
function writeGallery() {
  if (!fs.existsSync(OUT)) return;
  const have = new Set(fs.readdirSync(OUT));
  const cards = PAGES.filter(p => have.has(`${p.name}-light.png`) || have.has(`${p.name}-dark.png`))
    .map(p => `<figure><figcaption>${p.name} <code>${p.url}</code></figcaption><div>${(['light', 'dark'] as const)
      .map(t => (have.has(`${p.name}-${t}.png`) ? `<a href="${p.name}-${t}.png"><img src="${p.name}-${t}.png" loading="lazy"></a>` : '<span></span>'))
      .join('')}</div></figure>`)
    .join('\n');
  fs.writeFileSync(
    path.join(OUT, 'index.html'),
    `<!doctype html><meta charset="utf-8"><title>Theme sweep: ${path.basename(OUT)}</title><style>
body{margin:0;padding:16px;background:#111;color:#ddd;font:13px system-ui;display:grid;grid-template-columns:repeat(auto-fill,minmax(560px,1fr));gap:16px}
figcaption{margin-bottom:4px;font-weight:600}code{color:#888;font-weight:400}figure{margin:0}figure div{display:grid;grid-template-columns:1fr 1fr;gap:4px}
img{width:100%;aspect-ratio:16/10;object-fit:cover;object-position:left top;border:1px solid #333;display:block}</style>\n${cards}`,
  );
}

const linksApi =`/workspaces/${ws}/agents/${env.onlineAgentId}/share-links`;
let api: APIRequestContext | undefined;
let shareToken = '';
let shareLinkId: number | undefined;
let isSiteAdmin = false;

test.describe('theme sweep', () => {
  test.skip(!hasCredentials, missingCredentialsMessage);
  test.describe.configure({ mode: 'serial' });

  test.beforeAll(async () => {
    const login = await request.newContext({ baseURL: env.apiURL });
    const res = await login.post('/auth/login', { data: { email: env.email, password: env.password } });
    const { token } = await res.json();
    await login.dispose();
    api = await request.newContext({ baseURL: env.apiURL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } });

    const me = await api.get('/auth/me');
    isSiteAdmin = me.ok() && (await me.json()).role === 'SITE_ADMIN';

    const share = await api.post(linksApi, { data: { expires_in_seconds: 3600 } });
    if (share.ok()) {
      const body = await share.json();
      shareToken = body.token;
      shareLinkId = body.share_link?.id;
    }
  });

  test.afterAll(async () => {
    if (api && shareLinkId) await api.delete(`${linksApi}/${shareLinkId}`);
    await api?.dispose();
    writeGallery();
  });

  for (const theme of ['light', 'dark'] as const) {
    for (const p of PAGES) {
      const group = p.group ?? 'app';
      test(`${p.name} (${theme})`, async ({ browser }) => {
        test.skip(group === 'admin' && !isSiteAdmin, 'E2E_EMAIL is not a site admin');
        test.skip(group === 'shared' && !shareToken, 'could not create a share link');

        const signedOut = group === 'auth' || group === 'shared';
        const context = await browser.newContext({
          ...VIEWPORT,
          colorScheme: theme,
          ...(signedOut ? { storageState: { cookies: [], origins: [] } } : {}),
        });
        await context.addInitScript(t => localStorage.setItem('netwatcher-theme', t), theme);
        const page = await context.newPage();
        await page.goto(p.url.replace('{token}', shareToken));
        await page.waitForLoadState('networkidle', { timeout: 15_000 }).catch(() => {});
        await page.waitForTimeout(p.settle ?? 1500);
        await page.addStyleTag({ content: '.nw-toast-host{display:none!important} *{caret-color:transparent!important}' });
        await page.screenshot({ path: path.join(OUT, `${p.name}-${theme}.png`), fullPage: true });
        await context.close();
      });
    }
  }
});
