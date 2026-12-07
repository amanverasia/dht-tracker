import { defineConfig } from '@playwright/test'

// Browser smoke tests against the real binary: the Go server with the built UI
// embedded, a tiny crawler of its own, and headless Chromium. They guard what
// jsdom cannot: canvas and WebGL drawing, the /ws socket, and view routing.
// Run with `npm run e2e` (needs Go, and `npx playwright install chromium` once).
const PORT = 8099

export default defineConfig({
  testDir: 'e2e',
  timeout: 60_000,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: { baseURL: `http://127.0.0.1:${PORT}`, trace: 'retain-on-failure' },
  webServer: {
    // Build the UI, embed it, and start a fresh server on a scratch data dir.
    command: 'npm run build && cd .. && rm -rf bin/e2e-data && go build -o bin/dhtviz-e2e ./cmd/dhtviz && exec bin/dhtviz-e2e -config web/e2e/config.toml',
    url: `http://127.0.0.1:${PORT}/healthz`,
    timeout: 240_000,
    reuseExistingServer: false,
  },
})
