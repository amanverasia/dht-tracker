import { defineConfig } from 'vitest/config'

export default defineConfig({
  // The first-load entry is small; the graph lens (cosmos.gl) and the drawer
  // (Plot, d3, world-atlas) are loaded on demand. The cosmos.gl chunk alone is
  // about 580 kB. Vite's warning is only advisory; scripts/check-bundle.mjs
  // holds the real per-chunk budgets and fails CI.
  // Two pages: the app, and the small card for iframes (/embed).
  build: { outDir: 'dist', emptyOutDir: true, assetsDir: 'assets', chunkSizeWarningLimit: 700, rollupOptions: { input: { index: 'index.html', embed: 'embed.html' } } },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:8090',
      '/healthz': 'http://127.0.0.1:8090',
      '/ws': { target: 'ws://127.0.0.1:8090', ws: true },
    },
  },
  // styles.test.ts reads the stylesheet's text, which Vitest stubs out unless
  // CSS processing is on for it.
  test: { environment: 'node', css: { include: [/styles\.css/] }, exclude: ['e2e/**', 'node_modules/**'] },
})
