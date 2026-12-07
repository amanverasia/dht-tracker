import * as Plot from '@observablehq/plot'
import { feature } from 'topojson-client'
import world from 'world-atlas/countries-110m.json'
import { h } from '../dom'
import { bytes, count, pct } from '../format'
import { countryLink } from '../links'
import { cssVar } from '../theme'
import type {
  Bucket, ClientEco, CountryCompliance, DailyRollup, HostingFlow, HostingLifetimes,
  Lifetime, PrefixLatency, Referrals, SourceStat, SwarmHealth, SwarmPoint, TreemapTile,
} from '../types'
import { bucketDeltas, type DayNight, squarify } from './insight'
import { barRows, breakGaps, countryAlpha2ByNumeric, countryValues, orderedBuckets, shortLabel } from './shape'
import { nightPolygon, subsolarPoint, terminatorLine } from './solar'
import { downloadCSV } from './export'

// Chart builders. Each takes a title, its accessible name, and describes
// itself in a sentence (the latest values, or the top entries) for screen
// readers; the *Table functions give the same data as a table for a
// 'Show data' disclosure, so exact values never need a hover. Labels (AS orgs, clients, words, cities) are untrusted: they
// only ever reach Plot as data values, which Plot renders as SVG text nodes.
// Never use Plot.html here. Colours are read from the theme tokens each time a
// chart is built; the stats view rebuilds its charts on a theme change.

const ink = () => cssVar('--ink') || '#1c1b19'
const blue = () => cssVar('--blue') || '#2b4c7e'
const rust = () => cssVar('--rust') || '#c2410c'
const hair = () => cssVar('--hair') || '#d8d2c4'
const paper = () => cssVar('--paper') || '#faf8f3'
const cats = () => ([['--cat3', '#5b7f5e'], ['--cat4', '#8a6d3b'], ['--cat5', '#6b4c7e'], ['--cat6', '#3f7f86'], ['--cat-other', '#8a8477']] as const)
  .map(([v, d]) => cssVar(v) || d)
// palette is the ordinal range for series: eight distinct colours. A chart
// must never plot more series than this, or colours would repeat.
export const palette = () => [blue(), rust(), ink(), ...cats()]
type Row = { t: Date; v: number; s: string }

// exact writes a value in full (two decimals at most); percent values are
// fractions.
const exact = (v: number, percent?: boolean) => (percent ? `${+(v * 100).toFixed(1)}%` : String(+v.toFixed(2)))

// latest describes each series by its newest value.
function latest(rows: Row[], percent?: boolean): string {
  const last = new Map<string, Row>()
  for (const r of rows) {
    if (!Number.isFinite(r.v)) continue
    const prev = last.get(r.s)
    if (!prev || +r.t >= +prev.t) last.set(r.s, r)
  }
  if (!last.size) return 'No data yet.'
  return `Latest: ${[...last.values()].map(r => `${r.s} ${exact(r.v, percent)}`).join(', ')}.`
}

function table(head: string[], body: (string | Node)[][], csvName = 'dht-data.csv'): HTMLDetailsElement {
  const csvBtn = h('button', { type: 'button', class: 'btn-inline csv-btn' }, 'Download CSV')
  csvBtn.addEventListener('click', () => {
    const rowsText = body.map(r => r.map(c => (c instanceof Node ? (c.textContent ?? '') : c)))
    downloadCSV(csvName, head, rowsText)
  })
  return h('details', { class: 'data' }, h('summary', {}, 'Show data'),
    csvBtn,
    h('table', {}, h('thead', {}, h('tr', {}, ...head.map(c => h('th', { scope: 'col' }, c)))),
      h('tbody', {}, ...body.map(r => h('tr', {}, ...r.map(c => (c instanceof Node ? c : h('td', {}, c))))))))
}

// linesTable lists a time series, newest first, one column per series. Long
// ranges are thinned to at most 48 rows (always keeping the newest).
export function linesTable(rows: Row[], opts: { percent?: boolean } = {}): HTMLDetailsElement {
  const series = [...new Set(rows.map(r => r.s))]
  const at = new Map<number, Map<string, number>>()
  for (const r of rows) {
    if (!at.has(+r.t)) at.set(+r.t, new Map())
    at.get(+r.t)?.set(r.s, r.v)
  }
  const times = [...at.keys()].sort((a, b) => b - a)
  const step = Math.ceil(times.length / 48) || 1
  const shown = times.filter((_, i) => i % step === 0)
  const when = (t: number) => new Date(t).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })
  return table(['time', ...series], shown.map(t => [h('th', { scope: 'row' }, when(t)),
    ...series.map(s => { const v = at.get(t)?.get(s); return v === undefined ? '–' : exact(v, opts.percent) })]))
}

// barTable lists ranked buckets. With href, each row's name is a link (to a
// panel about that row), so keyboard and screen-reader users get what a click
// on the bar gives.
export function barTable(buckets: Bucket[] | undefined, n = 15, href?: (key: string) => string | undefined): HTMLDetailsElement {
  const list = (buckets ?? []).slice(0, n)
  return table(['name', 'count'], barRows(buckets, n).map((d, i) => {
    const to = href?.(list[i]?.key ?? '')
    return [to ? h('td', {}, h('a', { href: to }, d.label)) : d.label, String(d.count)]
  }))
}

export function histTable(buckets: Bucket[] | undefined): HTMLDetailsElement {
  return table(['bucket', 'count'], orderedBuckets(buckets).map(d => [d.key, String(d.count)]))
}

const style = () => ({ background: 'transparent', color: ink(), fontFamily: '"IBM Plex Mono", monospace', fontSize: '11px' })

export function bar(buckets: Bucket[] | undefined, opts: { width?: number; n?: number; fill?: string; title?: string; href?: (key: string) => string | undefined } = {}) {
  // The band scale is keyed by row id (labels can repeat); ticks show the label.
  const data = barRows(buckets, opts.n ?? 15)
  const labelOf = new Map(data.map(d => [d.id, d.label]))
  const all = (buckets ?? []).length
  const top = data.slice(0, 3)
  const keys = (buckets ?? []).slice(0, data.length).map(b => b.key)
  const link = opts.href
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: top.length ? `Top ${top.length} of ${all}: ${top.map(d => `${d.label} ${d.count}`).join(', ')}.` : 'No data yet.',
    width: opts.width ?? 480, height: Math.max(120, data.length * 20 + 30), marginLeft: 170, style: style(),
    x: data.length ? { grid: true, label: null } : { grid: true, label: null, domain: [0, 1], ticks: [0, 1] }, y: { label: null, domain: data.map(d => d.id), tickFormat: (id: string) => shortLabel(labelOf.get(id) ?? '') },
    // The full label stays available as a native tooltip (rendered as text).
    marks: [Plot.barX(data, { x: 'count', y: 'id', fill: opts.fill ?? blue(), title: (d: { label: string; count: number }) => `${d.label}: ${d.count}`,
      ...(link ? { href: (d: { id: string }) => link(keys[Number(d.id)] ?? ''), target: '_self' } : {}) }), Plot.ruleX([0], { stroke: hair() })],
  })
}

export function hist(buckets: Bucket[] | undefined, opts: { width?: number; fill?: string; title?: string } = {}) {
  const data = orderedBuckets(buckets)
  const most = data.reduce<{ key: string; count: number } | undefined>((m, d) => (!m || d.count > m.count ? d : m), undefined)
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: most ? `Most common: ${most.key} (${most.count}) of ${data.length} buckets.` : 'No data yet.',
    width: opts.width ?? 480, height: 180, style: style(),
    x: { label: null, domain: data.map(d => d.key) }, y: { grid: true, label: null },
    marks: [Plot.barY(data, { x: 'key', y: 'count', fill: opts.fill ?? blue() }), Plot.ruleY([0], { stroke: hair() })],
  })
}

// lines draws one line per series. y: 'symlog' suits series whose sizes
// differ by orders of magnitude (and, unlike log, keeps zeros).
export function lines(rows: Row[], opts: { width?: number; percent?: boolean; colors?: string[]; restarts?: Date[]; y?: 'linear' | 'symlog'; title?: string } = {}) {
  const series = [...new Set(rows.map(r => r.s))]
  // Crawler restarts reset the in-memory counts, so mark them where they fall
  // inside the plotted range (never stretching the time axis).
  const times = rows.map(r => +r.t)
  const lo = Math.min(...times), hi = Math.max(...times)
  const restarts = (opts.restarts ?? []).filter(d => +d >= lo && +d <= hi)
  // Label one restart per cluster (deploys often come in bursts); every
  // restart still gets its rule. Labels stay at least one label's width
  // (about 48 px at 9 px mono) apart at the width the chart is drawn.
  const width = opts.width ?? 480
  const minGap = (hi - lo) * 48 / Math.max(1, width - 76)
  const labelled: Date[] = []
  for (const d of [...restarts].sort((a, b) => +a - +b)) { const last = labelled.at(-1); if (last === undefined || +d - +last >= minGap) labelled.push(d) }
  // The last label flips to the left of its rule near the right edge (below);
  // then it needs two label widths from the one before.
  const end = labelled.at(-1), prev = labelled.at(-2)
  if (end !== undefined && prev !== undefined && hi - +end < minGap && +end - +prev < 2 * minGap) labelled.splice(-2, 1)
  const muted = cssVar('--muted') || '#6b665c'
  // A symlog axis ticks at zero and powers of ten, up to the next power
  // above the data; its default (linear) ticks would pile up at the top.
  let logY: { domain: number[]; ticks: number[]; tickFormat: (v: number) => string } | undefined
  if (opts.y === 'symlog') {
    const max = Math.max(1, ...rows.map(r => r.v).filter(Number.isFinite))
    const top = Math.max(10, 10 ** Math.ceil(Math.log10(max)))
    const ticks = [0]
    // (1 would sit a few pixels above 0 and overprint it.)
    for (let p = 10; p <= top; p *= 10) ticks.push(p)
    // Each tick gets its own SI prefix (1, 10, 1k, 10k), not one shared one.
    const si = (v: number) => (v >= 1e6 ? `${v / 1e6}M` : v >= 1e3 ? `${v / 1e3}k` : String(v))
    logY = { domain: [0, top], ticks, tickFormat: si }
  }
  const hasPos = rows.some(r => Number.isFinite(r.v) && r.v > 0)
  const singlePoint = rows.length > 0 && lo === hi
  const xOpts = singlePoint
    ? { type: 'time' as const, label: null, domain: [new Date(lo - 12 * 3600_000), new Date(hi + 12 * 3600_000)] }
    : { type: 'time' as const, label: null }
  const dataMark = singlePoint
    ? Plot.dot(rows, { x: 't', y: 'v', fill: 's', r: 4, title: (r: Row) => `${r.s}: ${exact(r.v, opts.percent)}` })
    : Plot.lineY(breakGaps(rows), { x: 't', y: 'v', stroke: 's', z: 's', strokeWidth: 1.2 })
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: latest(rows, opts.percent),
    marginLeft: 56, width, height: 200, style: style(),
    x: xOpts, y: { type: opts.y ?? 'linear', grid: true, label: null, percent: opts.percent, tickFormat: opts.percent ? undefined : '~s', ...(opts.y !== 'symlog' && !hasPos ? { domain: [0, 1] } : {}), ...logY },
    color: { domain: series, range: opts.colors ?? palette(), legend: series.length > 1 },
    marks: [
      Plot.ruleX(restarts, { stroke: muted, strokeDasharray: '3,3', strokeWidth: 1 }),
      // A label too close to the right edge would be clipped ("res…"), so it
      // sits on the left of its rule instead.
      Plot.text(labelled.filter(d => hi - +d >= minGap), { x: (d: Date) => d, text: () => 'restart', frameAnchor: 'top', textAnchor: 'start', dx: 3, dy: 4, fill: muted, fontSize: 9 }),
      Plot.text(labelled.filter(d => hi - +d < minGap), { x: (d: Date) => d, text: () => 'restart', frameAnchor: 'top', textAnchor: 'end', dx: -3, dy: 4, fill: muted, fontSize: 9 }),
      dataMark,
      Plot.ruleY([0], { stroke: hair() }),
    ],
  })
}

// stacked draws series as stacked areas, for parts of one whole (the
// reasons a fetch failed, say).
export function stacked(rows: Row[], opts: { width?: number; title?: string; percent?: boolean; colors?: string[] } = {}) {
  const series = [...new Set(rows.map(r => r.s))]
  // Stack by hand (in series order) so a gap row stays NaN and breaks every
  // band; Plot's own stack would treat it as zero and draw across.
  const base = new Map<number, number>()
  const order = new Map(series.map((s, i) => [s, i]))
  const data = breakGaps(rows).sort((a, b) => (order.get(a.s) ?? 0) - (order.get(b.s) ?? 0)).map(r => {
    if (!Number.isFinite(r.v)) return { ...r, y1: NaN, y2: NaN }
    const y1 = base.get(+r.t) ?? 0
    base.set(+r.t, y1 + r.v)
    return { ...r, y1, y2: y1 + r.v }
  })
  const hasPos = data.some(d => Number.isFinite(d.y2) && d.y2 > 0)
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: latest(rows, opts.percent),
    marginLeft: 56, width: opts.width ?? 480, height: 200, style: style(),
    x: { type: 'time', label: null }, y: { grid: true, label: null, percent: opts.percent, tickFormat: opts.percent ? undefined : '~s', ...(!hasPos ? { domain: [0, 1] } : {}) },
    color: { domain: series, range: opts.colors ?? palette(), legend: series.length > 1 },
    marks: [
      Plot.areaY(data, { x: 't', y1: 'y1', y2: 'y2', fill: 's', fillOpacity: 0.85 }),
      Plot.ruleY([0], { stroke: hair() }),
    ],
  })
}

// biome-ignore lint/suspicious/noExplicitAny: world-atlas ships untyped TopoJSON
const topo = world as any
// biome-ignore lint/suspicious/noExplicitAny: topojson-client's feature() is loosely typed
const land = (feature(topo, topo.objects.countries) as any).features as { id?: string }[]

export function worldMap(countries: Bucket[] | undefined, cities: Bucket[] | undefined, opts: { width?: number; title?: string; terminatorAt?: number } = {}) {
  const values = countryValues(countries)
  const alpha2 = countryAlpha2ByNumeric(countries)
  const max = Math.max(1, ...values.values())
  const dots = (cities ?? []).filter(c => c.lat !== undefined && c.lon !== undefined)
    .map(c => ({ lon: c.lon, lat: c.lat, count: c.count, label: c.label || c.key }))
  const sun = opts.terminatorAt !== undefined ? [subsolarPoint(opts.terminatorAt)] : []
  const dark = document.documentElement.dataset.theme === 'dark'
  return Plot.plot({
    ariaLabel: opts.title,
    ariaDescription: countries?.length ? `Most alive nodes: ${countries.slice(0, 3).map(c => `${c.label || c.key} ${c.count}`).join(', ')}.` : 'No data yet.',
    width: opts.width ?? 640, projection: 'equal-earth', style: style(),
    color: { type: 'sqrt', domain: [0, max], range: [paper(), blue()], legend: true, label: 'alive nodes', tickFormat: '~s' },
    marks: [
      ...(opts.terminatorAt !== undefined && dark ? [Plot.sphere({ fill: ink(), fillOpacity: 0.055, stroke: 'none' })] : []),
      // world-atlas ids are zero-padded ISO numeric strings, matching countryValues keys.
      Plot.geo(land, {
        fill: (d: { id?: string }) => (d.id ? values.get(d.id) ?? 0 : 0),
        stroke: hair(), strokeWidth: 0.4,
        href: (d: { id?: string }) => { const c = d.id ? alpha2.get(d.id) : undefined; return c ? `#country=${c}` : undefined },
        target: '_self',
      }),
      ...(opts.terminatorAt !== undefined ? [
        Plot.geo(nightPolygon(opts.terminatorAt), { fill: dark ? '#000' : ink(), fillOpacity: dark ? 0.5 : 0.14, stroke: 'none', pointerEvents: 'none' }),
        Plot.geo(terminatorLine(opts.terminatorAt), { stroke: ink(), strokeOpacity: 0.55, strokeWidth: 1, strokeDasharray: '4,3', fill: 'none', pointerEvents: 'none' }),
        Plot.dot(sun, { x: 'lon', y: 'lat', r: 4.5, fill: rust(), stroke: paper(), strokeWidth: 1.5, title: () => 'Subsolar noon' }),
      ] : []),
      Plot.dot(dots, { x: 'lon', y: 'lat', r: 'count', fill: rust(), fillOpacity: 0.5, stroke: rust(), strokeWidth: 0.5, title: 'label' }),
      Plot.sphere({ stroke: hair() }),
    ],
  })
}

// heatmap draws the day/night figure: one row per country, one column per UTC
// hour, shaded by how busy that country is then compared with its own busiest
// hour. Its data is also offered as a table (heatTable).
export function heatmap(d: DayNight, opts: { width?: number; title?: string } = {}) {
  const name = (c: string) => shortLabel(d.names[c] ?? c, 18)
  const rows = d.countries.map(name)
  const cells = d.cells.filter(c => Number.isFinite(c.rel)).map(c => ({ ...c, name: name(c.country) }))
  const hours = Array.from({ length: 24 }, (_, i) => i)
  const peak = (c: string) => d.cells.filter(x => x.country === c && Number.isFinite(x.rel)).sort((a, b) => b.rel - a.rel)[0]
  const peaks = d.countries.slice(0, 3).map(c => { const p = peak(c); return p ? `${d.names[c] ?? c} peaks at ${String(p.hour).padStart(2, '0')}:00 UTC` : '' }).filter(Boolean)
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: peaks.length ? `${peaks.join('; ')}.` : 'No data yet.',
    width: opts.width ?? 640, height: Math.max(120, rows.length * 22 + 50), marginLeft: 120, style: style(),
    x: { domain: hours, label: 'UTC hour', tickFormat: (v: number) => String(v).padStart(2, '0') },
    y: { domain: rows, label: null },
    color: { type: 'linear', domain: [0, 1], range: [paper(), blue()] },
    marks: [
      Plot.cell(cells, { x: 'hour', y: 'name', fill: 'rel', stroke: hair(), strokeWidth: 0.5,
        title: (c: { name: string; hour: number; mean: number }) => `${c.name}, ${String(c.hour).padStart(2, '0')}:00 UTC: about ${Math.round(c.mean)} alive nodes` }),
    ],
  })
}

export function heatTable(d: DayNight): HTMLDetailsElement {
  const hours = Array.from({ length: 24 }, (_, i) => i)
  const cell = (c: string, hr: number) => d.cells.find(x => x.country === c && x.hour === hr)
  return table(['country', ...hours.map(x => String(x).padStart(2, '0'))], d.countries.map(c => [d.names[c] ?? c,
    ...hours.map(hr => { const m = cell(c, hr)?.mean; return m === undefined || !Number.isFinite(m) ? '–' : String(Math.round(m)) })]))
}

// lifetimeBars draws, per category, how long its torrents stayed active
// (last seen minus first seen) as bars that each fill the width, split by
// duration.
export function lifetimeBars(lifetimes: Lifetime[], buckets: string[], opts: { width?: number; title?: string } = {}) {
  const rows = lifetimes.filter(l => l.total > 0).flatMap(l => buckets.map((b, i) => ({ category: l.category, bucket: b, count: l.counts[i] ?? 0 })))
  const cats = lifetimes.filter(l => l.total > 0).map(l => l.category)
  const longest = lifetimes.filter(l => l.total > 0).map(l => ({ c: l.category, share: (l.counts.at(-1) ?? 0) / l.total })).sort((a, b) => b.share - a.share)[0]
  return Plot.plot({
    ariaLabel: opts.title, ariaDescription: longest ? `${longest.c} has the most torrents active beyond ${buckets.at(-1)}: ${Math.round(longest.share * 100)}%.` : 'No data yet.',
    width: opts.width ?? 480, height: Math.max(120, cats.length * 24 + 70), marginLeft: 80, style: style(),
    x: { label: null, percent: true, grid: true }, y: { domain: cats, label: null },
    color: { domain: buckets, range: [rust(), ...palette().slice(3), blue()].slice(0, buckets.length), legend: true },
    marks: [Plot.barX(rows, Plot.stackX({ x: 'count', y: 'category', fill: 'bucket', offset: 'normalize', title: (r: { category: string; bucket: string; count: number }) => `${r.category}, active ${r.bucket}: ${r.count}` })), Plot.ruleX([0], { stroke: hair() })],
  })
}

export function lifetimeTable(lifetimes: Lifetime[], buckets: string[]): HTMLDetailsElement {
  return table(['category', ...buckets, 'total'], lifetimes.map(l => [l.category, ...buckets.map((_, i) => String(l.counts[i] ?? 0)), String(l.total)]))
}

const SVGNS = 'http://www.w3.org/2000/svg'
const svgEl = (tag: string, attrs: Record<string, string | number>, ...kids: (Node | string)[]) => {
  const e = document.createElementNS(SVGNS, tag)
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v))
  for (const k of kids) e.append(typeof k === 'string' ? document.createTextNode(k) : k)
  return e
}

// treemap draws bytes indexed as nested tiles: each category sized by its
// bytes, split into its biggest file types. The adult category is one plain
// tile with no breakdown. Labels are server text and only become SVG text nodes.
export function treemap(tiles: TreemapTile[], opts: { width?: number; title?: string } = {}) {
  const width = Math.max(280, opts.width ?? 640)
  const height = Math.round(Math.min(460, Math.max(280, width * 0.62)))
  const colors = palette()
  const items = tiles.filter(t => t.bytes > 0).map(t => ({ value: t.bytes, tile: t }))
  const total = items.reduce((s, i) => s + i.value, 0)
  const svg = svgEl('svg', { viewBox: `0 0 ${width} ${height}`, width, height, role: 'img', 'aria-label': opts.title ?? 'Bytes indexed by category' })
  const top = [...items].sort((a, b) => b.value - a.value).slice(0, 3)
  svg.setAttribute('aria-description', top.length ? `Biggest categories: ${top.map(i => `${i.tile.category} ${bytes(i.tile.bytes)}`).join(', ')}.` : 'No data yet.')
  const text = (x: number, y: number, s: string, size: number, weight = 400) => {
    const t = svgEl('text', { x, y, 'font-size': size, 'font-weight': weight, fill: ink(), 'font-family': '"IBM Plex Mono", monospace', 'pointer-events': 'none' }, s)
    return t
  }
  const clip = (s: string, w: number, size: number) => shortLabel(s, Math.max(0, Math.floor((w - 8) / (size * 0.62))))
  squarify(items, { x: 0, y: 0, w: width, h: height }).forEach((r, i) => {
    const t = r.tile
    const color = t.category === 'adult' ? (cssVar('--cat-other') || '#8a8477') : colors[i % colors.length] ?? blue()
    const g = svgEl('g', {})
    g.append(svgEl('title', {}, `${t.category}: ${bytes(t.bytes)} in ${t.count} torrents (${Math.round((t.bytes / total) * 100)}%)`))
    g.append(svgEl('rect', { x: r.x + 1, y: r.y + 1, width: Math.max(0, r.w - 2), height: Math.max(0, r.h - 2), fill: color, 'fill-opacity': 0.14, stroke: color, 'stroke-width': 1.5 }))
    const head = r.w > 54 && r.h > 18
    if (head) g.append(text(r.x + 6, r.y + 14, clip(`${t.category} ${bytes(t.bytes)}`, r.w, 11), 11, 600))
    // Inner tiles: the category's file types, below the label.
    const inner = { x: r.x + 4, y: r.y + (head ? 20 : 4), w: r.w - 8, h: r.h - (head ? 24 : 8) }
    if (t.category !== 'adult' && t.exts?.length && inner.w > 20 && inner.h > 14) {
      squarify(t.exts.map(e => ({ value: e.bytes, e })), inner).forEach(q => {
        const sub = svgEl('g', {})
        sub.append(svgEl('title', {}, `${t.category} · .${q.e.ext}: ${bytes(q.e.bytes)} in ${q.e.count} torrents`))
        sub.append(svgEl('rect', { x: q.x + 0.5, y: q.y + 0.5, width: Math.max(0, q.w - 1), height: Math.max(0, q.h - 1), fill: color, 'fill-opacity': 0.34 }))
        if (q.w > 38 && q.h > 14) sub.append(text(q.x + 4, q.y + 11, clip(q.e.ext === 'other' ? 'other' : `.${q.e.ext}`, q.w, 10), 10))
        g.append(sub)
      })
    } else if (t.category === 'adult' && r.w > 70 && r.h > 34) {
      g.append(text(r.x + 6, r.y + 30, clip('no detail shown', r.w, 10), 10))
    }
    svg.append(g)
  })
  return svg
}

export function treemapTable(tiles: TreemapTile[]): HTMLDetailsElement {
  return table(['category', 'size', 'torrents', 'biggest file types'], tiles.map(t => [t.category, bytes(t.bytes), String(t.count),
    t.category === 'adult' ? 'not shown' : (t.exts ?? []).slice(0, 5).map(e => `${e.ext === 'other' ? 'other' : `.${e.ext}`} ${bytes(e.bytes)}`).join(', ') || '–']), 'treemap.csv')
}

export function deltaTable(cur: Bucket[] | undefined, prev: Bucket[] | undefined, n = 15, href?: (k: string) => string | undefined): HTMLElement {
  const rows = bucketDeltas(cur, prev, n)
  if (!rows.length) return h('p', { class: 'label' }, 'No comparison data available.')
  return h('div', { class: 'eco-table-wrap diff-bar' },
    h('table', { class: 'eco-table' },
      h('thead', {}, h('tr', {}, h('th', {}, 'Name'), h('th', {}, 'Now'), h('th', {}, '24h ago'), h('th', {}, 'Δ'))),
      h('tbody', {}, ...rows.map(r => {
        const to = href?.(r.key)
        const dText = r.pctDelta === null ? 'new' : `${r.pctDelta >= 0 ? '+' : ''}${r.pctDelta.toFixed(1)}%`
        const dCls = r.pctDelta === null ? 'label' : r.pctDelta >= 0 ? 'delta-up num' : 'delta-down num'
        return h('tr', {},
          h('td', {}, to ? h('a', { href: to, class: 'entity-link' }, r.label) : r.label),
          h('td', { class: 'num' }, count(r.count)),
          h('td', { class: 'num' }, count(r.prevCount)),
          h('td', { class: dCls }, dText),
        )
      })),
    ),
  )
}

export function referralMap(ref: Referrals, opts: { width?: number; title?: string } = {}) {
  const coordOf = new Map(ref.nodes.map(n => [n.key, n]))
  const arcs = ref.flows.flatMap(f => {
    const a = coordOf.get(f.from), b = coordOf.get(f.to)
    if (!a || !b || f.from === f.to) return []
    return [{ x1: a.lon, y1: a.lat, x2: b.lon, y2: b.lat, from: f.from, to: f.to, count: f.count }]
  })
  const maxFlow = Math.max(1, ...arcs.map(a => a.count))
  const maxNode = Math.max(1, ...ref.nodes.map(n => n.count))
  return Plot.plot({
    ariaLabel: opts.title,
    ariaDescription: arcs.length ? `Top referral flow: ${arcs[0]?.from} to ${arcs[0]?.to} (${arcs[0]?.count}).` : 'No referral arcs yet.',
    width: opts.width ?? 640, projection: 'equal-earth', style: style(),
    marks: [
      Plot.geo(land, { fill: paper(), stroke: hair(), strokeWidth: 0.4 }),
      Plot.link(arcs, {
        x1: 'x1', y1: 'y1', x2: 'x2', y2: 'y2', curve: 'auto',
        stroke: blue(), strokeOpacity: 0.55,
        strokeWidth: (d: { count: number }) => Math.max(1, Math.min(5, Math.sqrt(d.count / maxFlow) * 4.5)),
        title: (d: { from: string; to: string; count: number }) => `${d.from} → ${d.to}: ${d.count} referrals`,
      }),
      Plot.dot(ref.nodes, {
        x: 'lon', y: 'lat',
        r: (d: { count: number }) => Math.max(2.5, Math.min(8, Math.sqrt(d.count / maxNode) * 8)),
        fill: rust(), fillOpacity: 0.75, stroke: paper(), strokeWidth: 0.5,
        href: (d: { key: string }) => `#country=${d.key}`, target: '_self',
        title: (d: { label: string; key: string; count: number }) => `${d.label || d.key}: ${count(d.count)} alive`,
      }),
      Plot.sphere({ stroke: hair() }),
    ],
  })
}

export function hostingMatrix(flows: HostingFlow[]): HTMLElement {
  const classes = ['hosting', 'residential', 'unknown']
  const total = flows.reduce((s, f) => s + f.count, 0) || 1
  const val = (from: string, to: string) => flows.find(f => f.from === from && f.to === to)?.count ?? 0
  return h('div', { class: 'eco-table-wrap' },
    h('table', { class: 'eco-table hosting-matrix' },
      h('thead', {}, h('tr', {}, h('th', {}, 'Referrer \\ Peer'), ...classes.map(c => h('th', {}, c)))),
      h('tbody', {}, ...classes.map(from => h('tr', {},
        h('th', { scope: 'row' }, from),
        ...classes.map(to => {
          const n = val(from, to)
          return h('td', { class: 'num' }, n ? `${count(n)} (${pct(n / total)})` : '0')
        }),
      ))),
    ),
  )
}

export function swarmHealthBars(rows: SwarmHealth[], opts: { width?: number; title?: string } = {}) {
  const states = ['healthy', 'balanced', 'leechHeavy', 'dead', 'unscraped'] as const
  const flat = rows.flatMap(r => states.map(st => ({ category: r.category, state: st, count: r[st] })))
  const catNames = rows.map(r => r.category)
  const hasPos = flat.some(d => d.count > 0)
  return Plot.plot({
    ariaLabel: opts.title,
    ariaDescription: catNames.length ? `Swarm health across ${catNames.length} categories.` : 'No swarm data yet.',
    width: opts.width ?? 480, height: Math.max(120, catNames.length * 24 + 60), marginLeft: 80, style: style(),
    x: hasPos ? { label: null, percent: true, grid: true } : { label: null, percent: true, domain: [0, 1], grid: true },
    y: { domain: catNames, label: null },
    color: { domain: [...states], range: [blue(), ...cats(), rust(), hair()].slice(0, states.length), legend: true },
    marks: [
      Plot.barX(flat, Plot.stackX({
        x: 'count', y: 'category', fill: 'state', offset: 'normalize',
        title: (r: { category: string; state: string; count: number }) => `${r.category} · ${r.state}: ${r.count}`,
      })),
      Plot.ruleX([0], { stroke: hair() }),
    ],
  })
}

export function swarmHealthTable(rows: SwarmHealth[]): HTMLDetailsElement {
  return table(['category', 'healthy', 'balanced', 'leech-heavy', 'dead', 'unscraped'],
    rows.map(r => [r.category, String(r.healthy), String(r.balanced), String(r.leechHeavy), String(r.dead), String(r.unscraped)]),
    'swarm-health.csv')
}

export function swarmScatter(points: SwarmPoint[], opts: { width?: number; title?: string } = {}) {
  const pts = points.filter(p => p.size > 0 && p.seeders + p.leechers > 0)
    .map(p => ({ category: p.category, size: p.size, swarm: p.seeders + p.leechers, seeders: p.seeders, leechers: p.leechers }))
  const hasPts = pts.length > 0
  return Plot.plot({
    ariaLabel: opts.title,
    ariaDescription: hasPts ? `Sample of ${pts.length} scraped torrents comparing size and swarm.` : 'No scraped swarm samples yet.',
    width: opts.width ?? 480, height: 240, marginLeft: 56, style: style(),
    x: { type: 'log', grid: true, label: 'size (bytes)', tickFormat: '~s', ...(hasPts ? {} : { domain: [1, 1e9] }) },
    y: { type: 'log', grid: true, label: 'swarm size', tickFormat: '~s', ...(hasPts ? {} : { domain: [1, 1000] }) },
    color: { legend: hasPts, range: palette() },
    marks: [
      Plot.dot(pts, {
        x: 'size', y: 'swarm', fill: 'category', fillOpacity: 0.65, r: 3,
        title: (d: { category: string; size: number; swarm: number }) => `${d.category}: ${bytes(d.size)}, swarm ${d.swarm}`,
      }),
    ],
  })
}

export function swarmScatterTable(points: SwarmPoint[]): HTMLDetailsElement {
  return table(['category', 'size bytes', 'seeders', 'leechers'],
    points.slice(0, 60).map(p => [p.category, String(p.size), String(p.seeders), String(p.leechers)]),
    'swarm-scatter.csv')
}

export function clientEcoTable(clients: ClientEco[], exotic: Bucket[]): HTMLElement {
  const mainTable = clients.length
    ? h('div', { class: 'eco-table-wrap' },
        h('table', { class: 'eco-table' },
          h('thead', {}, h('tr', {},
            h('th', {}, 'Client'), h('th', {}, 'Alive'), h('th', {}, 'Share'),
            h('th', {}, 'BEP 51'), h('th', {}, 'BEP 42'), h('th', {}, 'Hosting'), h('th', {}, 'Countries'),
          )),
          h('tbody', {}, ...clients.map(c => {
            const cNodes: (Node | string)[] = []
            c.countries.slice(0, 3).forEach((co, idx) => {
              if (idx) cNodes.push(', ')
              cNodes.push(countryLink(co.key, co.key))
            })
            return h('tr', {},
              h('td', {}, c.key),
              h('td', { class: 'num' }, count(c.count)),
              h('td', { class: 'num' }, `${c.sharePct.toFixed(1)}%`),
              h('td', { class: 'num' }, `${c.bep51Pct.toFixed(1)}%`),
              h('td', { class: 'num' }, `${c.bep42Pct.toFixed(1)}%`),
              h('td', { class: 'num' }, `${c.hostingPct.toFixed(1)}%`),
              h('td', {}, ...cNodes),
            )
          })),
        ),
      )
    : h('p', { class: 'label' }, 'No client matrix rows yet.')
  const exoticEl = exotic.length
    ? h('p', { class: 'label' }, `Exotic clients (>=5 alive): ${exotic.slice(0, 12).map(e => `${e.key} (${e.count})`).join(', ')}`)
    : null
  return h('div', {}, mainTable, exoticEl)
}

export function complianceTable(rows: CountryCompliance[]): HTMLElement {
  if (!rows.length) return h('p', { class: 'label' }, 'No country compliance data yet.')
  const top = rows.slice(0, 15)
  const tbl = h('div', { class: 'eco-table-wrap' },
    h('table', { class: 'eco-table' },
      h('thead', {}, h('tr', {}, h('th', {}, 'Country'), h('th', {}, 'Alive'), h('th', {}, 'BEP 42'), h('th', {}, 'BEP 51'), h('th', {}, 'Avg RTT'))),
      h('tbody', {}, ...top.map(r => h('tr', {},
        h('td', {}, countryLink(r.key, r.label ? `${r.label} (${r.key})` : r.key)),
        h('td', { class: 'num' }, count(r.count)),
        h('td', { class: 'num' }, `${r.bep42Pct.toFixed(1)}%`),
        h('td', { class: 'num' }, `${r.bep51Pct.toFixed(1)}%`),
        h('td', { class: 'num' }, r.avgRttMs ? `${Math.round(r.avgRttMs)} ms` : '–'),
      ))),
    ),
  )
  const dl = table(['country', 'alive', 'bep42_pct', 'bep51_pct', 'avg_rtt_ms'],
    rows.map(r => [r.key, String(r.count), r.bep42Pct.toFixed(1), r.bep51Pct.toFixed(1), r.avgRttMs ? String(Math.round(r.avgRttMs)) : '0']),
    'country-compliance.csv')
  return h('div', {}, tbl, dl)
}

export function latencyCurve(rows: PrefixLatency[], opts: { width?: number; title?: string } = {}) {
  const flat = rows.flatMap(r => [
    { bits: r.bits, ms: r.p50Ms, stat: 'p50' },
    { bits: r.bits, ms: r.p90Ms, stat: 'p90' },
  ])
  const hasPos = flat.some(d => d.ms > 0)
  return Plot.plot({
    ariaLabel: opts.title,
    ariaDescription: rows.length ? `Query RTT across ${rows.length} shared XOR prefix depths.` : 'No prefix latency samples yet.',
    width: opts.width ?? 480, height: 200, marginLeft: 56, style: style(),
    x: { label: 'shared prefix bits', domain: [0, 12], grid: true },
    y: { label: 'ms', grid: true, ...(hasPos ? {} : { domain: [0, 100] }) },
    color: { domain: ['p50', 'p90'], range: [blue(), rust()], legend: true },
    marks: [
      Plot.lineY(flat, { x: 'bits', y: 'ms', stroke: 'stat', strokeWidth: 1.6, marker: 'dot' }),
      Plot.ruleY([0], { stroke: hair() }),
    ],
  })
}

export function latencyCurveTable(rows: PrefixLatency[]): HTMLDetailsElement {
  return table(['prefix bits', 'samples', 'p50 ms', 'p90 ms'],
    rows.map(r => [String(r.bits), String(r.count), r.p50Ms.toFixed(1), r.p90Ms.toFixed(1)]),
    'prefix-latency.csv')
}

export function hostingChurnBars(hl: HostingLifetimes, buckets: string[], opts: { width?: number; title?: string } = {}) {
  const lt: Lifetime[] = [
    { category: 'hosting', counts: hl.hosting ?? [], total: (hl.hosting ?? []).reduce((a, b) => a + b, 0) },
    { category: 'residential', counts: hl.residential ?? [], total: (hl.residential ?? []).reduce((a, b) => a + b, 0) },
    { category: 'unknown', counts: hl.unknown ?? [], total: (hl.unknown ?? []).reduce((a, b) => a + b, 0) },
  ]
  const hasPos = lt.some(x => x.total > 0)
  if (!hasPos) {
    return Plot.plot({
      ariaLabel: opts.title, ariaDescription: 'No lifetime data yet.',
      width: opts.width ?? 480, height: 140, marginLeft: 90, style: style(),
      x: { domain: [0, 1], percent: true, grid: true }, y: { domain: ['hosting', 'residential'], label: null },
      marks: [Plot.ruleX([0], { stroke: hair() })],
    })
  }
  return lifetimeBars(lt, buckets, opts)
}

export function sourceComparison(rows: SourceStat[], opts: { width?: number; title?: string } = {}) {
  const buckets: Bucket[] = rows.map(r => ({ key: r.source, label: r.source, count: r.count }))
  return h('div', {},
    bar(buckets, { width: opts.width, title: opts.title }),
    rows.length ? h('div', { class: 'eco-table-wrap' },
      h('table', { class: 'eco-table' },
        h('thead', {}, h('tr', {}, h('th', {}, 'Source'), h('th', {}, 'Torrents'), h('th', {}, 'Avg size'), h('th', {}, 'Avg seeders'), h('th', {}, 'Top category'))),
        h('tbody', {}, ...rows.map(r => h('tr', {},
          h('td', {}, r.source),
          h('td', { class: 'num' }, count(r.count)),
          h('td', { class: 'num' }, bytes(r.avgSize)),
          h('td', { class: 'num' }, r.avgSeeders.toFixed(1)),
          h('td', {}, r.categories[0]?.key ?? '–'),
        ))),
      ),
    ) : h('p', { class: 'label' }, 'No source data yet.'),
    table(['source', 'count', 'bytes', 'avg_size', 'avg_seeders', 'avg_leechers'],
      rows.map(r => [r.source, String(r.count), String(r.bytes), String(Math.round(r.avgSize)), r.avgSeeders.toFixed(1), r.avgLeechers.toFixed(1)]),
      'discovery-sources.csv'),
  )
}

export function archiveLines(rollups: DailyRollup[], opts: { width?: number; title?: string } = {}) {
  const rows: Row[] = rollups.flatMap(r => {
    const t = new Date(`${r.day}T00:00:00Z`)
    return [
      { t, v: r.nodesAlivePeak, s: 'alive peak' },
      { t, v: r.nodesAliveAvg, s: 'alive avg' },
    ]
  })
  return lines(rows, { width: opts.width, title: opts.title })
}

export function archiveTable(rollups: DailyRollup[]): HTMLDetailsElement {
  return table(['day', 'alive peak', 'alive avg', 'torrents', 'bytes', 'BEP 51 %', 'BEP 42 %'],
    [...rollups].reverse().map(r => [r.day, String(r.nodesAlivePeak), String(r.nodesAliveAvg), String(r.torrentsIndexed), bytes(r.bytesIndexed), r.bep51Pct.toFixed(1), r.bep42Pct.toFixed(1)]),
    'daily-archive.csv')
}
