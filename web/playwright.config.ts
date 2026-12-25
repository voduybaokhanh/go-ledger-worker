import { defineConfig } from '@playwright/test';

// Use the Chrome installed on the machine (channel) to avoid downloading Playwright's browser.
// The Go server must already be running on :8080; ng serve is started automatically (proxying to :8080).
export default defineConfig({
  testDir: './e2e',
  testMatch: '*.e2e.ts',
  fullyParallel: false,
  workers: 1,
  reporter: 'list',
  use: { baseURL: 'http://127.0.0.1:4200', channel: 'chrome' },
  webServer: {
    command: 'npm start -- --host 127.0.0.1',
    url: 'http://127.0.0.1:4200',
    reuseExistingServer: true,
    timeout: 120_000,
  },
});
