import path from 'node:path';
import { defineConfig, devices } from '@playwright/test';

// Run through scripts/e2e/browser-test.sh, which starts the stack and sets
// the E2E_* variables. Failure artifacts (trace, screenshot, HTML report) go
// next to the service logs.
const output = process.env.E2E_OUTPUT_DIR || path.join(__dirname, '..', 'test-results');

export default defineConfig({
  testDir: __dirname,
  outputDir: path.join(output, 'test-results'),
  // One stack with one administrator: the tests build on each other. No
  // retries: a flaky step is a finding, and the setup runs only once anyway.
  workers: 1,
  retries: 0,
  forbidOnly: Boolean(process.env.CI),
  timeout: 180_000,
  expect: { timeout: 15_000 },
  reporter: [
    ['list'],
    ['html', { outputFolder: path.join(output, 'playwright-report'), open: 'never' }],
    ...(process.env.CI ? [['github'] as const] : []),
  ],
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.E2E_BASE_URL,
    actionTimeout: 15_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
});
