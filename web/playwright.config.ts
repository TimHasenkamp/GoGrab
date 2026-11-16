import { defineConfig, devices } from '@playwright/test';

// Mobile-first E2E suite. The SPA is built and served by `vite preview`; all
// /api calls are answered by an in-test fake (tests/e2e/fake-api.ts), so no
// Go server or database is needed.
//
// Admin flows need a WebAuthn authenticator with the PRF extension. Chromium
// provides one via CDP (virtual authenticator), so the admin specs run on
// Chromium-based phone profiles. The public customer page (@public) also runs
// on WebKit to catch iOS Safari quirks such as input zoom.
const PORT = 4173;

export default defineConfig({
  testDir: 'tests/e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? 'github' : 'list',
  use: {
    baseURL: `http://localhost:${PORT}`,
    trace: 'retain-on-failure'
  },
  projects: [
    { name: 'iphone-se', use: { ...devices['iPhone SE'], browserName: 'chromium' } },
    { name: 'pixel-7', use: { ...devices['Pixel 7'] } },
    { name: 'iphone-14-webkit', use: { ...devices['iPhone 14'] }, grep: /@public/ },
    { name: 'desktop', use: { ...devices['Desktop Chrome'] }, grep: /@desktop/ }
  ],
  webServer: {
    command: `npm run build && npx vite preview --port ${PORT} --strictPort`,
    url: `http://localhost:${PORT}/admin/login`,
    reuseExistingServer: !process.env.CI,
    timeout: 180_000
  }
});
