// Shared test fixture:
//  - skips everything when E2E credentials aren't configured;
//  - fails a test on uncaught page errors (`pageerror`) and on console.error
//    output, except known environmental noise (failed resource loads such as
//    the OUI lookup 503 when no OUI database is configured);
//  - provides `api`, an authenticated controller API client for setup/cleanup.
import fs from 'node:fs';
import { test as base, expect, request, type APIRequestContext, type Page } from '@playwright/test';
import { env, hasCredentials, missingCredentialsMessage, storageStatePath, SESSION_KEY } from './env';

/** Console errors matching any of these are treated as environmental noise. */
const IGNORED_CONSOLE_ERRORS: RegExp[] = [
  // Browser-generated line for any 4xx/5xx subresource or XHR.
  /Failed to load resource: the server responded with a status of \d{3}/,
  /net::ERR_/,
  // Live-update websocket reconnects while the controller restarts.
  /WebSocket/i,
  // Vite HMR client chatter when another process edits sources.
  /\[vite\]/,
];

type Fixtures = {
  /** Extra regexes a spec may add to the console-error allowlist. */
  allowConsoleErrors: RegExp[];
  errorGuard: void;
  api: APIRequestContext;
};

function readToken(): string {
  const state = JSON.parse(fs.readFileSync(storageStatePath, 'utf8'));
  const entry = state.origins?.[0]?.localStorage?.find((e: { name: string }) => e.name === SESSION_KEY);
  return entry ? JSON.parse(entry.value).token : '';
}

export const test = base.extend<Fixtures>({
  allowConsoleErrors: [[], { option: true }],

  errorGuard: [
    async ({ page, allowConsoleErrors }, use, testInfo) => {
      testInfo.skip(!hasCredentials, missingCredentialsMessage);
      const problems: string[] = [];
      const ignored = [...IGNORED_CONSOLE_ERRORS, ...allowConsoleErrors];
      page.on('pageerror', (err) => problems.push(`pageerror: ${err.message}\n${err.stack ?? ''}`));
      page.on('console', (msg) => {
        if (msg.type() !== 'error') return;
        const text = msg.text();
        if (ignored.some((re) => re.test(text))) return;
        problems.push(`console.error: ${text}`);
      });
      await use();
      if (problems.length) {
        await testInfo.attach('page-errors', { body: problems.join('\n\n'), contentType: 'text/plain' });
      }
      expect(problems, 'uncaught page errors / console errors during the test').toEqual([]);
    },
    { auto: true },
  ],

  api: async ({}, use) => {
    const ctx = await request.newContext({
      baseURL: env.apiURL,
      extraHTTPHeaders: { Authorization: `Bearer ${readToken()}` },
    });
    await use(ctx);
    await ctx.dispose();
  },
});

export { expect };
export type { Page } from '@playwright/test';

/** Unique, recognisable name for things a test creates. */
export function uniqueName(prefix: string) {
  return `e2e ${prefix} ${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

/** Collects failed (4xx/5xx or network-failed) requests whose URL matches `pattern`. */
export function trackFailedRequests(page: Page, pattern: RegExp, ignore: RegExp[] = []) {
  const failures: string[] = [];
  const skip = (url: string) => !pattern.test(url) || ignore.some((re) => re.test(url));
  page.on('response', (res) => {
    if (res.status() >= 400 && !skip(res.url())) failures.push(`${res.status()} ${res.request().method()} ${res.url()}`);
  });
  page.on('requestfailed', (req) => {
    // Aborted requests (navigation, unmounted components) aren't failures.
    const why = req.failure()?.errorText ?? '';
    if (!skip(req.url()) && !/ERR_ABORTED|cancelled/i.test(why)) failures.push(`FAILED ${req.method()} ${req.url()} (${why})`);
  });
  return failures;
}
