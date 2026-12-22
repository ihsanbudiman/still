import { defineConfig, devices } from '@playwright/test';

const engine = process.env.STILL_BROWSER ?? 'chromium';
if (engine !== 'chromium' && engine !== 'webkit' && engine !== 'firefox') {
  throw new Error('STILL_BROWSER must be chromium, webkit or firefox.');
}
const desktops = {
  chromium: { ...devices['Desktop Chrome'], channel: 'chromium' },
  webkit: devices['Desktop Safari'],
  firefox: devices['Desktop Firefox']
};
const baseURL = process.env.STILL_TEST_URL ?? 'http://127.0.0.1:8787';
const url = new URL(baseURL);
if (url.protocol !== 'http:' || !['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname)) {
  throw new Error('The browser suite only runs against a local Still instance.');
}

export default defineConfig({
  testDir: './tests',
  testIgnore: [
    ...(process.env.STILL_RUN_LOAD_TESTS === '1' ? [] : ['**/scale.spec.ts']),
    ...(process.env.STILL_POLICY_TEST === '1' ? [] : ['**/mandatory.spec.ts'])
  ],
  fullyParallel: false,
  workers: 1,
  forbidOnly: true,
  retries: 0,
  timeout: 30_000,
  expect: { timeout: 5000 },
  reporter: [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL,
    locale: 'en-US',
    timezoneId: 'Asia/Jakarta',
    contextOptions: { reducedMotion: 'reduce' },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure'
  },
  projects: [{ name: engine, use: desktops[engine] }]
});
