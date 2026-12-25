import { defineConfig } from '@playwright/test';

// Dùng Chrome cài sẵn trên máy (channel) để khỏi tải browser của Playwright.
// Go server phải chạy sẵn ở :8080; ng serve được dựng tự động (proxy tới :8080).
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
