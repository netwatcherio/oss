// Captures the documentation screenshots in docs/images/screenshots/.
//
//   E2E_EMAIL=… E2E_PASSWORD=… npm run screenshots
//
// Uses the same login setup and env vars as the e2e suite (e2e/README.md).
// Point it at a backend with realistic data: what's on screen is what ships.
import baseConfig from './playwright.config';
import { defineConfig } from '@playwright/test';

export default defineConfig({
  ...baseConfig,
  testMatch: '**/screenshots.capture.ts',
  outputDir: './e2e/test-results-screenshots',
  reporter: [['list']],
  retries: 0,
  timeout: 120_000,
  use: {
    ...baseConfig.use,
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 1,
    colorScheme: 'dark',
  },
  projects: [{ name: 'docs', use: { ...baseConfig.use, viewport: { width: 1440, height: 900 } } }],
});
