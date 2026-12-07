// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { bar, barTable, heatmap, heatTable, hist, histTable, lifetimeBars, lifetimeTable, lines, linesTable, stacked, treemap, treemapTable } from './charts'
import { dayNight } from './insight'
import { must } from '../must'

const rows = [0, 60, 120, 180].map(t => ({ t: new Date((1000 + t) * 1000), v: t, s: 'alive' }))

describe('lines', () => {
  it('marks restarts inside the time range with a labelled rule', () => {
    const svg = lines(rows, { restarts: [new Date(1090_000)] }) as Element
    expect(svg.textContent).toContain('restart')
    expect(svg.querySelector('[stroke-dasharray="3,3"]')).not.toBeNull()
  })
  it('labels only one restart per cluster, but draws every rule', () => {
    const wide = [0, 600, 1200, 1800, 2400, 3000, 3600].map(t => ({ t: new Date((1000 + t) * 1000), v: t, s: 'alive' }))
    const svg = lines(wide, { restarts: [new Date(1200_000), new Date(1260_000), new Date(1320_000), new Date(3400_000)] }) as Element
    expect((svg.textContent!.match(/restart/g) ?? []).length).toBe(2)
    expect(svg.querySelectorAll('[stroke-dasharray="3,3"] line, line[stroke-dasharray="3,3"]').length).toBe(4)
  })
  it('puts a restart label near the right edge on the left of its rule, so it is not clipped', () => {
    const hour = [0, 600, 1200, 1800, 2400, 3000, 3600].map(t => ({ t: new Date((1000 + t) * 1000), v: t, s: 'alive' }))
    // One restart mid-chart and a burst near the end (200 s and 30 s before
    // it): the burst gets one label, flipped left of its rule.
    const svg = lines(hour, { width: 480, restarts: [new Date(2800_000), new Date(4400_000), new Date(4570_000)] }) as Element
    const groups = [...svg.querySelectorAll('g[aria-label="text"]')]
    const anchored = (a: string) => groups.filter(g => g.getAttribute('text-anchor') === a).flatMap(g => [...g.querySelectorAll('text')]).length
    expect(anchored('end')).toBe(1)
    expect((svg.textContent!.match(/restart/g) ?? []).length).toBe(2)
  })
  it('ignores restarts outside the plotted time range', () => {
    const svg = lines(rows, { restarts: [new Date(5_000_000)] }) as Element
    expect(svg.textContent).not.toContain('restart')
    expect(svg.querySelector('[stroke-dasharray="3,3"]')).toBeNull()
  })
})

describe('colours (#22)', () => {
  const swatches = (el: Element) => [...el.querySelectorAll('[class$="-swatch"] > svg')].map(s => s.getAttribute('fill'))
  it('gives each of eight line series its own colour', () => {
    const names = ['s1', 's2', 's3', 's4', 's5', 's6', 's7', 's8']
    const many = names.flatMap((s, i) => [0, 60].map(t => ({ t: new Date((1000 + t) * 1000), v: t + i, s })))
    const fills = swatches(lines(many) as Element)
    expect(fills.length).toBe(8)
    expect(new Set(fills).size).toBe(8)
  })
  it('stacks series as areas, each with its own colour', () => {
    const names = ['a', 'b', 'c', 'd', 'e']
    const rows5 = names.flatMap((s, i) => [0, 60].map(t => ({ t: new Date((1000 + t) * 1000), v: i + 1, s })))
    const el = stacked(rows5) as Element
    const fills = swatches(el)
    expect(fills.length).toBe(5)
    expect(new Set(fills).size).toBe(5)
    expect(el.querySelectorAll('g[aria-label="area"] path').length).toBe(5)
  })
  it('can draw a symlog y axis, which keeps zeros', () => {
    const el = lines(rows, { y: 'symlog' }) as Element
    expect(el.querySelector('g[aria-label="line"] path')).not.toBeNull()
  })
})

describe('gaps and restart labels (#23)', () => {
  // Minutes 0-4, then nothing for an hour, then minutes 65-69.
  const gappy = [0, 1, 2, 3, 4, 65, 66, 67, 68, 69].map(m => ({ t: new Date((1000 + m * 60) * 1000), v: m, s: 'alive' }))
  const moves = (d: string | null) => (d?.match(/M/g) ?? []).length
  it('breaks the line across a gap in the data instead of drawing through it', () => {
    const svg = lines(gappy) as Element
    const path = svg.querySelector('g[aria-label="line"] path')!
    expect(moves(path.getAttribute('d'))).toBe(2)
  })
  it('keeps an unbroken series in one piece', () => {
    const svg = lines(rows) as Element
    expect(moves(svg.querySelector('g[aria-label="line"] path')!.getAttribute('d'))).toBe(1)
  })
  it('leaves a gap in stacked areas too', () => {
    const two = [...gappy, ...gappy.map(r => ({ ...r, s: 'other' }))]
    const svg = stacked(two) as Element
    for (const p of svg.querySelectorAll('g[aria-label="area"] path')) expect(moves(p.getAttribute('d'))).toBe(2)
  })
  it('never prints restart labels over each other, even on a narrow chart', () => {
    const hour = [0, 600, 1200, 1800, 2400, 3000, 3600].map(t => ({ t: new Date((1000 + t) * 1000), v: t, s: 'alive' }))
    // A restart every 9 minutes: 15% of the range, about 30 px apart at 280 px.
    const restarts = [0, 540, 1080, 1620, 2160, 2700, 3240].map(t => new Date((1000 + t) * 1000))
    const svg = lines(hour, { width: 280, restarts }) as Element
    const xs = [...svg.querySelectorAll('g[aria-label="text"] text')]
      .map(t => Number(/translate\(([-\d.]+)/.exec(t.getAttribute('transform') ?? '')?.[1] ?? t.getAttribute('x')))
      .sort((a, b) => a - b)
    expect(xs.length).toBeGreaterThan(1)
    for (let i = 1; i < xs.length; i++) expect(must(xs[i]) - must(xs[i - 1])).toBeGreaterThanOrEqual(44)
  })
})

describe('text alternatives (#63)', () => {
  const main = (el: Element) => (el.tagName.toLowerCase() === 'svg' ? el : el.querySelector('svg:not([width="15"])'))!
  const buckets = [{ key: 'a', label: 'Alpha', count: 40 }, { key: 'b', label: 'Beta', count: 30 }, { key: 'c', label: 'Gamma', count: 20 }, { key: 'd', label: 'Delta', count: 10 }]
  it('names line charts and summarises the latest values', () => {
    const two = [...rows, ...rows.map(r => ({ ...r, s: 'seen', v: r.v * 10 }))]
    const svg = main(lines(two, { title: 'Nodes over time' }) as Element)
    expect(svg.getAttribute('aria-label')).toBe('Nodes over time')
    expect(svg.getAttribute('aria-description')).toContain('alive 180')
    expect(svg.getAttribute('aria-description')).toContain('seen 1800')
  })
  it('names bar charts and lists the top three', () => {
    const svg = main(bar(buckets, { title: 'Top countries' }) as Element)
    expect(svg.getAttribute('aria-label')).toBe('Top countries')
    expect(svg.getAttribute('aria-description')).toBe('Top 3 of 4: Alpha 40, Beta 30, Gamma 20.')
  })
  it('names histograms and gives the largest bucket', () => {
    const svg = main(hist(buckets, { title: 'Sizes' }) as Element)
    expect(svg.getAttribute('aria-label')).toBe('Sizes')
    expect(svg.getAttribute('aria-description')).toContain('Most common: a (40)')
  })
  it('gives line data as a table of exact values, newest first', () => {
    const t = linesTable(rows)
    expect(t.tagName).toBe('DETAILS')
    expect(t.querySelector('summary')!.textContent).toBe('Show data')
    expect([...t.querySelectorAll('thead th')].map(th => th.textContent)).toEqual(['time', 'alive'])
    expect([...t.querySelectorAll('tbody tr td')].map(td => td.textContent)).toEqual(['180', '120', '60', '0'])
  })
  it('thins long series to at most 48 rows, always keeping the newest', () => {
    const long = Array.from({ length: 2880 }, (_, i) => ({ t: new Date(i * 60_000), v: i, s: 'x' }))
    const t = linesTable(long)
    const cells = [...t.querySelectorAll('tbody tr td')].map(td => td.textContent)
    expect(cells.length).toBeLessThanOrEqual(48)
    expect(cells[0]).toBe('2879')
  })
  it('gives bar and histogram data as tables, with labels as text', () => {
    const hostile = [{ key: 'x', label: '<img src=x onerror=alert(1)>', count: 3 }]
    const t = barTable(hostile)
    expect(t.querySelector('img')).toBeNull()
    expect(t.querySelector('tbody td')!.textContent).toBe('<img src=x onerror=alert(1)>')
    expect([...histTable(buckets).querySelectorAll('tbody tr')].length).toBe(4)
  })
})

describe('symlog ticks (#22)', () => {
  it('ticks a symlog axis at zero and powers of ten, so labels never pile up', () => {
    const wideRange = [0, 60, 120].flatMap(t => [{ t: new Date((1000 + t) * 1000), v: 60000 + t, s: 'sampled' }, { t: new Date((1000 + t) * 1000), v: t / 10, s: 'announced' }])
    const svg = (lines(wideRange, { y: 'symlog' }) as Element).querySelector('svg:not([width="15"])')!
    const ticks = [...svg.querySelectorAll('g[aria-label="y-axis tick label"] text')].map(t => t.textContent)
    expect(ticks).toEqual(['0', '10', '100', '1k', '10k', '100k'])
  })
})

describe('insight figures', () => {
  const tiles = [
    { category: 'video', bytes: 800, count: 4, exts: [{ ext: 'mkv', bytes: 600, count: 3 }, { ext: 'other', bytes: 200, count: 1 }] },
    { category: 'software', bytes: 150, count: 2, exts: [{ ext: 'iso', bytes: 150, count: 2 }] },
    { category: 'adult', bytes: 50, count: 1 },
  ]
  it('draws a treemap with the adult category as one tile without detail', () => {
    const svg = treemap(tiles, { width: 640, title: 'Bytes' }) as Element
    expect(svg.getAttribute('aria-label')).toBe('Bytes')
    expect(svg.getAttribute('aria-description')).toContain('video')
    const titles = [...svg.querySelectorAll('title')].map(t => t.textContent)
    expect(titles.some(t => t?.startsWith('video: '))).toBe(true)
    expect(titles.some(t => t?.includes('.mkv'))).toBe(true)
    expect(titles.filter(t => t?.startsWith('adult'))).toHaveLength(1)
    expect(titles.some(t => t?.includes('adult ·'))).toBe(false)
    // Untrusted labels are only ever text nodes.
    const evil = treemap([{ category: 'video', bytes: 100, count: 1, exts: [{ ext: '<img src=x onerror=alert(1)>', bytes: 100, count: 1 }] }]) as Element
    expect(evil.querySelector('img')).toBeNull()
    expect(treemap([]).querySelectorAll('rect').length).toBe(0)
  })
  it('gives the treemap a data table that leaves adult detail out', () => {
    const t = treemapTable(tiles)
    expect(t.textContent).toContain('.mkv')
    expect(t.textContent).toContain('not shown')
    expect(t.textContent).not.toContain('adult ·')
  })
  it('draws the day/night heatmap from per-hour averages', () => {
    const at = (h: number) => Date.UTC(2026, 10, 20, h) / 1000
    const d = dayNight([{ at: at(2), clients: [], countries: [{ key: 'DE', label: 'Germany', count: 5 }] }, { at: at(14), clients: [], countries: [{ key: 'DE', label: 'Germany', count: 9 }] }])
    const svg = heatmap(d, { width: 600, title: 'Follow the sun' }) as Element
    expect(svg.getAttribute('aria-label')).toBe('Follow the sun')
    expect(svg.getAttribute('aria-description')).toContain('Germany peaks at 14:00 UTC')
    expect(svg.querySelectorAll('rect').length).toBeGreaterThanOrEqual(2)
    expect(heatTable(d).textContent).toContain('Germany')
  })
  it('draws lifetimes as full-width bars per category', () => {
    const lt = [{ category: 'video', counts: [1, 1, 1, 1, 1, 5], total: 10 }, { category: 'books', counts: [0, 0, 0, 0, 0, 0], total: 0 }]
    const svg = lifetimeBars(lt, ['<5m', '5-30m', '30m-2h', '2-6h', '6-24h', '>24h'], { width: 500, title: 'Lifetimes' }) as Element
    expect(svg.textContent).toContain('video')
    expect(svg.textContent).not.toContain('books')
    expect(lifetimeTable(lt, ['a', 'b', 'c', 'd', 'e', 'f']).textContent).toContain('books')
  })
  it('links ranked rows when asked, in the bar and its table', () => {
    const asns = [{ key: 'AS1136', label: 'KPN B.V.', count: 9 }, { key: 'other', count: 3 }]
    const href = (k: string) => (k === 'other' ? undefined : `#as=${k}`)
    const svg = bar(asns, { href, n: 5 }) as Element
    // Plot sets xlink:href on SVG <a> elements; jsdom 31 excludes namespaced href from [href].
    expect([...svg.querySelectorAll('a')].map(a => a.getAttribute('href'))).toEqual(['#as=AS1136'])
    const t = barTable(asns, 5, href)
    expect(t.querySelector('a[href="#as=AS1136"]')?.textContent).toBe('KPN B.V.')
    expect(t.querySelectorAll('a').length).toBe(1)
  })
  it('draws a stacked share chart as percent', () => {
    const r = ['a', 'b'].flatMap(s => [0, 60].map(t => ({ t: new Date((1000 + t) * 1000), v: 0.5, s })))
    expect((stacked(r, { percent: true }) as Element).querySelector('[aria-description]')?.getAttribute('aria-description')).toContain('50%')
  })
  it('renders empty bar, empty lines, and all-zero stacked charts without NaN or 0.000000 ticks', () => {
    const emptyBar = bar([]) as Element
    expect(emptyBar.textContent).not.toContain('0.000000')
    expect(emptyBar.textContent).not.toContain('NaN')

    const emptyLines = lines([]) as Element
    expect(emptyLines.textContent).not.toContain('NaN')

    const zeroStacked = stacked(['video', 'audio'].flatMap(s => [0, 3600].map(t => ({ t: new Date((1000 + t) * 1000), v: 0, s })))) as Element
    expect(zeroStacked.textContent).not.toContain('NaN')
  })
})

describe('v2 observatory charts', () => {
  const noBadTicks = (el: Element) => {
    const txt = el.textContent ?? ''
    expect(txt).not.toContain('NaN')
    expect(txt).not.toContain('0.000000')
  }

  it('includes a CSV download button inside table disclosures and links countries on worldMap', async () => {
    const { barTable, worldMap } = await import('./charts')
    const tbl = barTable([{ key: 'DE', label: 'Germany', count: 42 }], 10, k => `#country=${k}`)
    const csvBtn = tbl.querySelector('button.csv-btn')
    expect(csvBtn?.textContent).toContain('Download CSV')
    expect(tbl.querySelector('a[href="#country=DE"]')).not.toBeNull()

    const origCtx = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = (() => new Proxy({}, { get: (_t, k) => (k === 'canvas' ? document.createElement('canvas') : () => {}), set: () => true })) as unknown as typeof HTMLCanvasElement.prototype.getContext
    try {
      const map = worldMap([{ key: 'DE', label: 'Germany', count: 42 }], [])
      const hrefs = [...map.querySelectorAll('a')].map(a => a.getAttribute('href') ?? a.getAttributeNS('http://www.w3.org/1999/xlink', 'href'))
      expect(hrefs).toContain('#country=DE')
    } finally {
      HTMLCanvasElement.prototype.getContext = origCtx
    }
  })

  it('renders empty and populated v2 charts without NaN or 0.000000 ticks', async () => {
    const {
      archiveLines, archiveTable, clientEcoTable, complianceTable, hostingChurnBars,
      hostingMatrix, latencyCurve, latencyCurveTable, referralMap, sourceComparison,
      swarmHealthBars, swarmHealthTable, swarmScatter, swarmScatterTable,
    } = await import('./charts')

    for (const emptyEl of [
      referralMap({ at: 0, windowSeconds: 300, total: 0, nodes: [], flows: [], hosting: [] }),
      hostingMatrix([]),
      swarmHealthBars([]),
      swarmScatter([]),
      clientEcoTable([], []),
      complianceTable([]),
      latencyCurve([]),
      hostingChurnBars({ hosting: [], residential: [], unknown: [] }, ['<5m', '>24h']),
      sourceComparison([]),
      archiveLines([]),
    ]) {
      noBadTicks(emptyEl)
    }

    const popEls = [
      referralMap({
        at: 100, windowSeconds: 300, total: 20,
        nodes: [{ key: 'DE', label: 'Germany', lat: 51, lon: 10, count: 12 }, { key: 'US', label: 'United States', lat: 38, lon: -97, count: 8 }],
        flows: [{ from: 'DE', to: 'US', count: 12 }],
        hosting: [{ from: 'hosting', to: 'residential', count: 10 }],
      }),
      hostingMatrix([{ from: 'hosting', to: 'residential', count: 10 }]),
      swarmHealthBars([{ category: 'video', unscraped: 5, dead: 1, leechHeavy: 2, balanced: 3, healthy: 4 }]),
      swarmHealthTable([{ category: 'video', unscraped: 5, dead: 1, leechHeavy: 2, balanced: 3, healthy: 4 }]),
      swarmScatter([{ category: 'video', size: 1024 * 1024, seeders: 10, leechers: 2 }]),
      swarmScatterTable([{ category: 'video', size: 1024 * 1024, seeders: 10, leechers: 2 }]),
      clientEcoTable(
        [{ key: 'libtorrent', count: 50, sharePct: 50, bep51Pct: 80, bep42Pct: 60, hostingPct: 20, lifetimes: [], countries: [{ key: 'DE', count: 30 }] }],
        [{ key: 'exoticX', count: 6 }],
      ),
      complianceTable([{ key: 'DE', label: 'Germany', count: 50, bep42Pct: 60, bep51Pct: 80, avgRttMs: 42 }]),
      latencyCurve([{ bits: 0, count: 100, p50Ms: 35, p90Ms: 90 }, { bits: 4, count: 50, p50Ms: 28, p90Ms: 75 }]),
      latencyCurveTable([{ bits: 0, count: 100, p50Ms: 35, p90Ms: 90 }]),
      hostingChurnBars({ hosting: [1, 2], residential: [3, 4], unknown: [0, 1] }, ['<5m', '>24h']),
      sourceComparison([{ source: 'sample', count: 100, bytes: 1_000_000, avgSize: 10_000, avgSeeders: 4.2, avgLeechers: 1.5, categories: [{ key: 'video', count: 80 }] }]),
      archiveLines([{
        day: '2026-11-20', nodesAlivePeak: 1200, nodesAliveAvg: 950, nodesSeenAvg: 4000, torrentsIndexed: 50000,
        bytesIndexed: 1e12, queriesPerSecAvg: 120, responseRateAvg: 0.72, bep51Pct: 45, bep42Pct: 62,
        topCountries: [], topClients: [], topCategories: [],
      }]),
      archiveTable([{
        day: '2026-11-20', nodesAlivePeak: 1200, nodesAliveAvg: 950, nodesSeenAvg: 4000, torrentsIndexed: 50000,
        bytesIndexed: 1e12, queriesPerSecAvg: 120, responseRateAvg: 0.72, bep51Pct: 45, bep42Pct: 62,
        topCountries: [], topClients: [], topCategories: [],
      }]),
    ]
    for (const el of popEls) noBadTicks(el)
    const singleArch = popEls[popEls.length - 2]
    expect(singleArch?.textContent ?? '').not.toContain('⚠')
    expect(popEls[5]?.textContent).toContain('1048576')
    expect(popEls[6]?.querySelector('a[href="#country=DE"]')).not.toBeNull()
    expect(popEls[7]?.querySelector('a[href="#country=DE"]')?.textContent).toContain('Germany')
  })
})
