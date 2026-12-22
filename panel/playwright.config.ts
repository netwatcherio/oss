import fs from 'node:fs';
import { defineConfig, devices } from '@playwright/test';
import { env, storageStatePath } from './e2e/env';

// Use the locally installed Google Chrome when present so no browser download
// is needed; otherwise fall back to Playwright's bundled Chromium
// (`npx playwright install chromium`).
const hasChrome =
  process.platform === 'darwin'
    ? fs.existsSync('/Applications/Google Chrome.app')
    : process.platform === 'win32' || fs.existsSync('/usr/bin/google-chrome') || fs.existsSync('/opt/google/chrome/chrome');

const startDevServer = !process.env.E2E_NO_WEBSERVER;

export default defineConfig({
  testDir: './e2e',
  // *.e2e.ts (not *.spec.ts) so vitest's default glob doesn't pick these up.
  testMatch: '**/*.e2e.ts',
  outputDir: './e2e/test-results',
  // Specs share one seeded workspace; keep them serial to avoid cross-talk.
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: [['list'], ['html', { outputFolder: './e2e/playwright-report', open: 'never' }]],
  globalSetup: './e2e/global-setup.ts',
  use: {
    baseURL: env.baseURL,
    storageState: storageStatePath,
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    ...(hasChrome ? { channel: 'chrome' } : {}),
  },
  projects: [{ name: 'chrome', use: { ...devices['Desktop Chrome'], ...(hasChrome ? { channel: 'chrome' } : {}) } }],
  // Reuses a dev server already on E2E_BASE_URL, otherwise starts `vite`.
  webServer: startDevServer
    ? {
        command: 'npm run dev',
        url: env.baseURL,
        reuseExistingServer: true,
        timeout: 120_000,
        stdout: 'ignore',
        stderr: 'pipe',
      }
    : undefined,
});
