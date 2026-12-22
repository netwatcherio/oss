# Panel end-to-end tests (Playwright)

Browser tests that drive the real panel against a running controller: auth,
workspaces, the agent and probe pages, reports, alert rules, share links,
members and profile.

## Prerequisites

1. **Backend running with seed data.** Start Postgres, ClickHouse and the
   controller as described in [`docs/development.md`](../../docs/development.md),
   then create:
   - a user (register via the panel or `POST /auth/register`);
   - a workspace that user owns (default name `Dev Workspace`, id `1`);
   - agent `1`, connected and reporting, with a PING probe (id `1`, target `1.1.1.1`);
   - agent `2`, created but **never connected** (to exercise the setup state).

   IDs and names can be overridden with env vars (see below) if your database differs.

2. **A browser.** If Google Chrome is installed it's used directly
   (`channel: 'chrome'`), so nothing is downloaded. Otherwise run
   `npx playwright install chromium` once.

3. **The panel dev server.** If something is already serving `E2E_BASE_URL`
   it's reused; otherwise Playwright starts `npm run dev` itself and stops it
   afterwards. Set `E2E_NO_WEBSERVER=1` to never start one.

## Run

```sh
cd panel
export E2E_EMAIL='you@example.test'
export E2E_PASSWORD='…'
npm run test:e2e                 # headless, list reporter + HTML report
npm run test:e2e -- reports      # one spec file
npm run test:e2e -- --headed     # watch it
npm run test:e2e:ui              # Playwright UI mode
npm run test:e2e:report          # open the last HTML report
```

Credentials are read from the environment only. Never commit them. Without
`E2E_EMAIL` / `E2E_PASSWORD` every test is skipped with a message.

| Variable | Default | Purpose |
|---|---|---|
| `E2E_EMAIL`, `E2E_PASSWORD` | (required) | Login used by all specs |
| `E2E_BASE_URL` | `http://localhost:3000` | Panel |
| `E2E_API_URL` | `http://localhost:8080` | Controller (login, test cleanup) |
| `E2E_WORKSPACE_ID` / `E2E_WORKSPACE_NAME` | `1` / `Dev Workspace` | Seeded workspace |
| `E2E_AGENT_ID` | `1` | Online agent with data |
| `E2E_UNINITIALIZED_AGENT_ID` | `2` | Never-connected agent |
| `E2E_PING_PROBE_ID` / `E2E_PING_PROBE_TARGET` | `1` / `1.1.1.1` | PING probe on the online agent |
| `E2E_NO_WEBSERVER` | unset | Don't auto-start `npm run dev` |

## How it's put together

- `global-setup.ts` logs in once through `POST /auth/login` and writes the
  session to localStorage (`netwatcher.session`, the same shape `src/session.ts`
  uses) into `e2e/.auth/user.json`. Specs start authenticated. `auth.e2e.ts`
  opts out and starts logged out.
- `fixtures.ts` exports the `test` all specs use. It has:
  - an automatic **error guard** that fails a test on any uncaught page error
    and on `console.error` output, ignoring environmental noise (failed
    resource loads such as `/lookup/oui` 503s, websocket reconnects, Vite HMR).
    A spec can allow more with `test.use({ allowConsoleErrors: [/…/] })`;
  - `api`, an authenticated controller client for setup and cleanup;
  - `uniqueName()` and `trackFailedRequests()` helpers.
- Specs are named `*.e2e.ts` (not `*.spec.ts`) so Vitest's unit-test glob
  doesn't pick them up.
- Tests that create data (reports, alert rules, share links) use unique names
  and delete leftovers through the API in `afterEach`, so the suite can be
  rerun against the same database. They run serially (`workers: 1`) because
  they share one workspace.
- Artifacts (traces, screenshots on failure, HTML report) go to
  `e2e/test-results/` and `e2e/playwright-report/`, both git-ignored.

## Known issues

Tests marked `test.fixme` document app bugs and are skipped until the bug is
fixed. Each one has a comment explaining it.
