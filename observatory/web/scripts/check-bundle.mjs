// Fails when a built chunk outgrows its budget, so size creep shows up in CI
// instead of as a chunkSizeWarningLimit warning nobody reads. Budgets sit about
// 10% above the sizes measured on 27 Oct 2026 (bytes, uncompressed); raise one
// deliberately, with the reason in the commit, when a dependency really grows.
import { readdirSync, statSync } from 'node:fs'

const BUDGETS = [
  // Raised for observatory v3 shell wiring, settings store, terminal/compare/tour/wire/almanac routing.
  ['index-', 86_000, 'first-load entry'],
  // Raised from 640 kB on 24 Nov 2026: the @cosmos.gl/graph upgrade grew the
  // lazily loaded graph chunk to about 676 kB.
  ['graph-', 700_000, 'cosmos.gl graph lens'],
  // Raised for Protocol tab charts, Dispatch strip, 24h diff, Macro archive, and CSV/PNG export.
  ['stats-', 435_000, 'Stats view (Plot, d3, atlas)'],
  ['webgl-device-', 101_000, 'cosmos.gl WebGL device'],
  // Added Nov 2026: overlays and the embeddable card, each its own chunk.
  ['learn-', 15_000, 'glossary overlay + Kademlia stepper'],
  ['node-', 5_000, 'About this node overlay'],
  ['as-', 3_000, 'network owner overlay'],
  ['embed-', 6_000, 'embeddable live card'],
  ['country-', 5_000, 'Country Explorer overlay'],
  ['api-', 7_500, 'API, feeds & terminal explorer overlay'],
  ['palette-', 6_000, 'Quick command palette'],
  // Raised from 3 kB for 8-voice Web Audio synthesis, pitch/density/events controls.
  ['sound-', 5_500, 'Radio Observatory soundscape'],
  ['specimen-', 6_000, 'SHA-1 specimen postcard'],
  ['seismograph-', 6_000, '4-channel ink-drum seismograph'],
  ['settings-', 10_000, 'Settings modal'],
  ['terminal-', 8_000, 'Observatory browser terminal'],
  ['wire-', 6_000, 'KRPC Wire teletype overlay'],
  ['compare-', 8_000, 'Country & AS head-to-head compare'],
  ['almanac-', 10_000, 'DHT Broadsheet printable edition'],
  ['tours-', 7_000, 'Interactive guided tours dock'],
]
// Raised for the cosmos.gl upgrade and all lazy observatory v2/v3 overlays/charts.
const TOTAL = 1_560_000

const dir = new URL('../dist/assets/', import.meta.url)
const js = readdirSync(dir).filter(f => f.endsWith('.js')).map(f => [f, statSync(new URL(f, dir)).size])
const kb = n => `${(n / 1000).toFixed(1)} kB`

let failed = false
for (const [prefix, limit, what] of BUDGETS) {
  const hit = js.filter(([f]) => f.startsWith(prefix))
  if (!hit.length) { console.error(`budget: no chunk named ${prefix}*, update scripts/check-bundle.mjs`); failed = true; continue }
  for (const [f, size] of hit) {
    const over = size > limit
    failed ||= over
    console.log(`${over ? 'OVER' : 'ok  '} ${f.padEnd(34)} ${kb(size).padStart(9)} / ${kb(limit)}  ${what}`)
  }
}
const total = js.reduce((n, [, s]) => n + s, 0)
if (total > TOTAL) failed = true
console.log(`${total > TOTAL ? 'OVER' : 'ok  '} ${'all JS'.padEnd(34)} ${kb(total).padStart(9)} / ${kb(TOTAL)}`)
if (failed) {
  console.error('\nchunk sizes, largest first:')
  for (const [f, s] of [...js].sort((a, b) => b[1] - a[1]).slice(0, 8)) console.error(`  ${kb(s).padStart(9)}  ${f}`)
  process.exit(1)
}
