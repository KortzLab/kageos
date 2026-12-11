import { defineConfig, devices } from '@playwright/test';

// Runs against the production build served by kaged itself, so the real
// content security policy and TLS are in force. See e2e/global-setup.ts.
export default defineConfig({
  testDir: 'e2e',
  testMatch: '*.e2e.ts',
  globalSetup: './e2e/global-setup.ts',
  fullyParallel: false,
  workers: 1,
  timeout: 60_000,
  reporter: 'list',
  use: {
    baseURL: 'https://127.0.0.1:7443',
    // kaged serves a self-signed certificate until a domain is configured.
    ignoreHTTPSErrors: true,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } } }],
});
