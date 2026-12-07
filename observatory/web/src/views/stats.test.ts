// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mountStats } from './stats'
import { must } from '../must'

const evil = '<img src=x onerror="window.__pwned=1">'

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); document.body.replaceChildren() })

const okJSON = (body: unknown) => new Response(JSON.stringify(body), { status: 200 })
const tabs = (root: HTMLElement) => [...root.querySelectorAll('.stats-head button')].map(b => b.textContent)
const pressed = (root: HTMLElement) => root.querySelector('.stats-head [aria-pressed="true"]')!.textContent

describe('stats view', () => {
  it('TestXSS: hostile names in search results and the query render as text', async () => {
    const fetchFn = vi.fn(async (_url: string) => okJSON([
      { infohash: 'c'.repeat(40), name: evil, size: 1, files: 1, category: 'video', seeders: 0, leechers: 0, firstSeen: 1, lastSeen: 1 },
    ]))
    vi.stubGlobal('fetch', fetchFn)
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, { query: evil })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    expect(String(must(fetchFn.mock.calls[0])[0])).toContain('/api/search?q=' + encodeURIComponent(evil))
    expect(root.querySelector('img')).toBeNull()
    expect(root.querySelector('.tlist')!.textContent).toContain('<img src=x')
    expect(root.querySelector('h3')!.textContent).toContain('<img src=x')
    expect(root.querySelector('.stats-head')!.textContent).toContain('<img src=x')
    expect((window as any).__pwned).toBeUndefined()
    view.destroy()
    expect(root.querySelector('.stats-view')).toBeNull()
  })

  it('focuses its heading when switched to, but not when it is the page the visit landed on (#29)', () => {
    vi.stubGlobal('fetch', vi.fn(async () => okJSON({})))
    const root = document.createElement('div')
    document.body.append(root)
    let view = mountStats(root, {})
    expect(document.activeElement).toBe(root.querySelector('.stats-head h2'))
    view.destroy()
    ;(document.activeElement as HTMLElement | null)?.blur()
    view = mountStats(root, { focus: false })
    expect(document.activeElement).toBe(document.body)
    view.destroy()
  })
  it('has no Search tab until something is searched', () => {
    vi.stubGlobal('fetch', vi.fn(async () => okJSON({})))
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, {})
    expect(tabs(root)).toEqual(['Network', 'Protocol', 'Torrents', 'Trends', 'Boards', 'Crawler'])
    view.destroy()
  })
  it('a search adds one results tab named after the query, and ✕ goes back', async () => {
    const fetchFn = vi.fn(async (_url: string) => okJSON(String(_url).includes('/api/search') ? [] : {}))
    vi.stubGlobal('fetch', fetchFn)
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, {})
    ;[...root.querySelectorAll<HTMLButtonElement>('.stats-head button')].find(b => b.textContent === 'Crawler')!.click()
    view.search('ubuntu')
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(c => String(c[0]).includes('/api/search?q=ubuntu'))).toBe(true))
    expect(pressed(root)).toBe('“ubuntu”')
    view.search('blender') // replaces, never stacks
    expect(tabs(root).filter(t => t?.startsWith('“'))).toEqual(['“blender”'])
    ;(root.querySelector('.stats-head button[aria-label="Close search results"]') as HTMLButtonElement).click()
    expect(tabs(root)).toEqual(['Network', 'Protocol', 'Torrents', 'Trends', 'Boards', 'Crawler'])
    expect(pressed(root)).toBe('Crawler')
    view.destroy()
  })
  it('the range picker hides on search results, where it does not apply', () => {
    vi.stubGlobal('fetch', vi.fn(async () => okJSON([])))
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, { query: 'x' })
    expect((root.querySelector('.stats-head select') as HTMLSelectElement).hidden).toBe(true)
    view.destroy()
  })
  it('stops refreshing once destroyed', async () => {
    vi.useFakeTimers()
    const fetchFn = vi.fn(async (_url: string) => okJSON({}))
    vi.stubGlobal('fetch', fetchFn)
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, {})
    await vi.advanceTimersByTimeAsync(61_000)
    const before = fetchFn.mock.calls.length
    expect(before).toBeGreaterThan(0)
    view.destroy()
    await vi.advanceTimersByTimeAsync(180_000)
    expect(fetchFn.mock.calls.length).toBe(before)
  })
})

// fakeAPI answers every endpoint the Stats view calls with plausible data, so
// charts and lists actually render.
const ihA = 'a'.repeat(40), ihB = 'b'.repeat(40)
const tor = (ih: string, name: string) => ({ infohash: ih, name, size: 1e6, files: 2, category: 'video', seeders: 3, leechers: 1, firstSeen: 1, lastSeen: 1 })
function fakeAPI(over: (url: string) => Promise<Response> | undefined = () => undefined) {
  return vi.fn(async (input: string) => {
    const url = String(input)
    const o = over(url)
    if (o) return o
    if (url.startsWith('/api/series/batch')) {
      const metrics = new URL(url, 'http://x').searchParams.getAll('metric')
      return okJSON(metrics.map(m => ({ metric: m, points: [0, 60, 120].map(t => ({ t: 1000 + t, v: t + 1 })) })))
    }
    if (url.startsWith('/api/distributions')) return okJSON({ countries: [{ key: 'DE', count: 3 }] })
    if (url.startsWith('/api/torrents/recent')) return okJSON([tor(ihA, 'alpha'), tor(ihB, 'beta')])
    if (url.startsWith('/api/torrents/top')) return okJSON([tor(ihB, 'beta')])
    if (url.startsWith('/api/search')) return okJSON([tor(ihA, 'alpha')])
    return okJSON({})
  })
}
const mountOn = (opts: Parameters<typeof mountStats>[1] = {}) => {
  const root = document.createElement('div')
  document.body.append(root)
  return { root, view: mountStats(root, opts) }
}

describe('stats refresh (#5)', () => {
  it('a background refresh never shows the loading placeholder and keeps the old content until the new is ready', async () => {
    vi.useFakeTimers()
    let release: (() => void) | undefined
    let gate = false
    vi.stubGlobal('fetch', fakeAPI(url => gate && url.startsWith('/api/series') ? new Promise(res => { release = () => res(okJSON([])) }) : undefined))
    const { root, view } = mountOn({ section: 'torrents' })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    gate = true
    await vi.advanceTimersByTimeAsync(60_000)
    expect(root.querySelector('.grid')!.textContent).not.toContain('loading…')
    expect(root.querySelector('.tlist li')).not.toBeNull()
    release?.()
    await vi.advanceTimersByTimeAsync(10)
    expect(root.querySelector('.grid')!.textContent).not.toContain('loading…')
    view.destroy()
  })
  it('keeps the scroll position across a timed refresh', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', fakeAPI())
    const { root, view } = mountOn({ section: 'torrents' })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    const sv = root.querySelector('.stats-view') as HTMLElement
    const grid = root.querySelector('.grid') as HTMLElement
    // jsdom has no layout: model a browser clamping scrollTop to 0 whenever
    // the content shrinks to a single line.
    let top = 0
    Object.defineProperty(sv, 'scrollTop', { configurable: true, get: () => (grid.childElementCount < 2 ? 0 : top), set: v => { top = v } })
    sv.scrollTop = 1200
    const mo = new MutationObserver(() => { if (grid.childElementCount < 2) top = 0 })
    mo.observe(grid, { childList: true })
    await vi.advanceTimersByTimeAsync(60_000)
    await vi.advanceTimersByTimeAsync(10)
    mo.disconnect()
    expect(sv.scrollTop).toBe(1200)
    view.destroy()
  })
  it('a focused torrent row keeps focus across a timed refresh', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', fakeAPI())
    const { root, view } = mountOn({ section: 'torrents' })
    await vi.waitFor(() => expect(root.querySelectorAll('.tlist li').length).toBe(3))
    const row = must(root.querySelectorAll<HTMLElement>('.tlist li button')[1])
    row.focus()
    expect(document.activeElement).toBe(row)
    const calls = (fetch as any).mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    await vi.advanceTimersByTimeAsync(10)
    expect((fetch as any).mock.calls.length).toBeGreaterThan(calls)
    const active = document.activeElement as HTMLElement
    expect(active.closest('.tlist')).not.toBeNull()
    expect(active.textContent).toContain('beta')
    view.destroy()
  })
  it('skips timed refreshes while the page is hidden', async () => {
    vi.useFakeTimers()
    const fetchFn = fakeAPI()
    vi.stubGlobal('fetch', fetchFn)
    const { root, view } = mountOn({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.figure')).not.toBeNull())
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    const before = fetchFn.mock.calls.length
    await vi.advanceTimersByTimeAsync(180_000)
    expect(fetchFn.mock.calls.length).toBe(before)
    hidden.mockRestore()
    view.destroy()
  })
  it('a theme change redraws from cached data without refetching', async () => {
    const fetchFn = fakeAPI()
    vi.stubGlobal('fetch', fetchFn)
    const { root, view } = mountOn({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.figure svg')).not.toBeNull())
    const before = fetchFn.mock.calls.length
    const oldSvg = root.querySelector('.figure svg')
    window.dispatchEvent(new Event('themechange'))
    await new Promise(r => setTimeout(r, 0))
    expect(fetchFn.mock.calls.length).toBe(before)
    expect(root.querySelector('.figure svg')).not.toBe(oldSvg)
    expect(root.querySelector('.grid')!.textContent).not.toContain('loading…')
    view.destroy()
  })
})

// jsdom has no canvas; Plot's colour-ramp legend (the world map) draws on
// one. A do-nothing 2D context lets the Network tab render.
function stubCanvas() {
  const ctx = new Proxy({}, { get: (_t, k) => (k === 'canvas' ? document.createElement('canvas') : () => {}), set: () => true })
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(ctx as any)
  vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue('data:,')
}

describe('chart labels and colours (#22)', () => {
  // The text a chart itself shows: legends and axes, not headings, captions
  // or torrent lists.
  const chartText = (f: Element) => [...f.querySelectorAll('figure > div, figure > svg, .figure > svg')].map(e => {
    const c = e.cloneNode(true) as Element
    c.querySelectorAll('style').forEach(st => { st.remove() })
    return c.textContent
  }).join(' ')
  const rawKey = /\b[a-z][a-z0-9]*(?:[._][a-z0-9]+)+\b/i
  for (const section of ['network', 'torrents', 'crawler'] as const) {
    it(`shows no raw metric key on the ${section} tab, and no two series in a chart share a colour`, async () => {
      stubCanvas()
      vi.stubGlobal('fetch', fakeAPI())
      const { root, view } = mountOn({ section })
      await vi.waitFor(() => expect(root.querySelectorAll('.figure svg').length).toBeGreaterThan(3))
      for (const f of root.querySelectorAll('.grid > .figure')) {
        const text = chartText(f)
        expect(text, f.querySelector('h3')!.textContent!).not.toMatch(rawKey)
        const fills = [...f.querySelectorAll('[class$="-swatch"] > svg')].map(s => s.getAttribute('fill'))
        expect(new Set(fills).size, f.querySelector('h3')!.textContent!).toBe(fills.length)
      }
      view.destroy()
      vi.restoreAllMocks()
    })
  }
  it('draws fetch outcomes apart from the sampled hashes, with failures grouped', async () => {
    vi.stubGlobal('fetch', fakeAPI())
    const { root, view } = mountOn({ section: 'torrents' })
    await vi.waitFor(() => expect(root.querySelector('.figure svg')).not.toBeNull())
    const byTitle = (t: string) => [...root.querySelectorAll('.figure')].find(f => f.querySelector('h3')!.textContent === t)
    const legend = (f: Element | undefined) => [...(f?.querySelectorAll('[class$="-swatch"]') ?? [])].map(s => s.textContent)
    const outcomes = legend(byTitle('Fetch outcomes'))
    expect(outcomes).toContain('fetched')
    expect(outcomes).toContain('failed')
    expect(outcomes).not.toContain('sampled from nodes')
    expect(legend(byTitle('Found by source'))).toContain('sampled from nodes')
    expect(legend(byTitle('Why fetches failed')).length).toBe(5)
    view.destroy()
  })
})

describe('shareable Stats URLs (#24)', () => {
  const button = (root: HTMLElement, text: string) => [...root.querySelectorAll<HTMLButtonElement>('.stats-head button')].find(b => b.textContent === text)!
  it('opens on the tab, range and search it was given', () => {
    vi.stubGlobal('fetch', fakeAPI())
    const { root, view } = mountOn({ section: 'crawler', range: '6h' })
    expect(pressed(root)).toBe('Crawler')
    expect((root.querySelector('.stats-head select') as HTMLSelectElement).value).toBe('6h')
    expect(String((fetch as any).mock.calls[0][0])).toContain('range=6h')
    view.destroy()
  })
  it('reports tab and search changes as new history entries, and range changes in place', () => {
    vi.stubGlobal('fetch', fakeAPI())
    const nav = vi.fn()
    const { root, view } = mountOn({ onNavigate: nav })
    button(root, 'Torrents').click()
    expect(nav).toHaveBeenLastCalledWith('#stats/torrents', 'push')
    const sel = root.querySelector('.stats-head select') as HTMLSelectElement
    sel.value = '6h'
    sel.dispatchEvent(new Event('change'))
    expect(nav).toHaveBeenLastCalledWith('#stats/torrents&range=6h', 'replace')
    view.search('a&b')
    expect(nav).toHaveBeenLastCalledWith('#search=a%26b', 'push')
    expect(view.hash()).toBe('#search=a%26b')
    ;(root.querySelector('.stats-head button[aria-label="Close search results"]') as HTMLButtonElement).click()
    expect(nav).toHaveBeenLastCalledWith('#stats/torrents&range=6h', 'push')
    view.destroy()
  })
  it('follows the URL (back and forward) without adding history', async () => {
    const fetchFn = fakeAPI()
    vi.stubGlobal('fetch', fetchFn)
    const nav = vi.fn()
    const { root, view } = mountOn({ onNavigate: nav })
    view.apply({ section: 'crawler', range: '1h' })
    expect(pressed(root)).toBe('Crawler')
    expect((root.querySelector('.stats-head select') as HTMLSelectElement).value).toBe('1h')
    view.apply({ query: 'ubuntu' })
    expect(pressed(root)).toBe('“ubuntu”')
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(c => String(c[0]).includes('/api/search?q=ubuntu'))).toBe(true))
    view.apply({})
    expect(pressed(root)).toBe('Network')
    expect(tabs(root)).toEqual(['Network', 'Protocol', 'Torrents', 'Trends', 'Boards', 'Crawler'])
    expect(nav).not.toHaveBeenCalled()
    view.destroy()
  })
  it('offers a link to the search results', async () => {
    vi.stubGlobal('fetch', fakeAPI())
    const { root, view } = mountOn({ query: 'ubuntu' })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    const copy = [...root.querySelectorAll('.grid button')].find(b => b.textContent === 'copy link')
    expect(copy).toBeDefined()
    view.destroy()
  })
})

describe('resizing (#54)', () => {
  it('redraws charts at the new width after a resize, without refetching', async () => {
    vi.useFakeTimers()
    let notify: (() => void) | undefined
    vi.stubGlobal('ResizeObserver', class { constructor(cb: () => void) { notify = cb } observe() {} unobserve() {} disconnect() {} })
    const fetchFn = fakeAPI()
    vi.stubGlobal('fetch', fetchFn)
    const { root, view } = mountOn({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.figure svg')).not.toBeNull())
    const grid = root.querySelector('.grid') as HTMLElement
    const widthOf = () => (root.querySelector('.figure svg:not([width="15"])') as SVGElement).getAttribute('width')
    expect(widthOf()).toBe('280') // jsdom: no layout, so the minimum
    const before = fetchFn.mock.calls.length
    const first = root.querySelector('.figure svg')
    let w = 0
    Object.defineProperty(grid, 'clientWidth', { configurable: true, get: () => w })
    // Same column width: nothing to redraw.
    notify?.()
    await vi.advanceTimersByTimeAsync(300)
    expect(root.querySelector('.figure svg')).toBe(first)
    w = 1000 // two columns of 488
    notify?.()
    notify?.()
    await vi.advanceTimersByTimeAsync(100)
    expect(widthOf()).toBe('280') // debounced
    await vi.advanceTimersByTimeAsync(200)
    expect(widthOf()).toBe('488')
    expect(fetchFn.mock.calls.length).toBe(before)
    view.destroy()
  })
})

describe('search results (#58)', () => {
  const t = (i: number, o: Record<string, number>) => ({ ...tor(String(i).repeat(40), `r${i}`), ...o })
  const results = [t(1, { seeders: 5, size: 300, firstSeen: 100, files: 1 }), t(2, { seeders: 50, size: 100, firstSeen: 300, files: 2 }), t(3, { seeders: 1, size: 900, firstSeen: 200, files: 1 })]
  const names = (root: HTMLElement) => [...root.querySelectorAll('.tlist li .name')].map(n => n.textContent)
  it('spans the grid, sorts on demand without refetching, and shows age and plurals', async () => {
    const fetchFn = fakeAPI(url => url.startsWith('/api/search') ? Promise.resolve(okJSON(results)) : undefined)
    vi.stubGlobal('fetch', fetchFn)
    const { root, view } = mountOn({ query: 'r' })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    expect(root.querySelector('.grid > .figure')!.classList.contains('wide')).toBe(true)
    expect(names(root)).toEqual(['r1', 'r2', 'r3'])
    const calls = fetchFn.mock.calls.length
    const sortBy = (label: string) => [...root.querySelectorAll<HTMLButtonElement>('.sort button')].find(b => b.textContent === label)!.click()
    sortBy('seeders')
    expect(names(root)).toEqual(['r2', 'r1', 'r3'])
    sortBy('size')
    expect(names(root)).toEqual(['r3', 'r1', 'r2'])
    sortBy('newest')
    expect(names(root)).toEqual(['r2', 'r3', 'r1'])
    expect(root.querySelector('.sort [aria-pressed="true"]')!.textContent).toBe('newest')
    sortBy('relevance')
    expect(names(root)).toEqual(['r1', 'r2', 'r3'])
    expect(fetchFn.mock.calls.length).toBe(calls)
    const metas = [...root.querySelectorAll('.tlist li .meta')].map(m => m.textContent)
    expect(metas[0]).toContain('1 file ·')
    expect(metas[0]).not.toContain('1 files')
    expect(metas[1]).toContain('2 files')
    expect(metas[0]).toMatch(/first seen .*ago/)
    view.destroy()
  })
  it('says it is searching while the search runs', async () => {
    vi.stubGlobal('fetch', fakeAPI(url => url.startsWith('/api/search') ? new Promise(() => {}) : undefined))
    const { root, view } = mountOn({ query: 'slow' })
    expect(root.querySelector('.grid')!.textContent).toContain('searching…')
    view.destroy()
  })
  it('notes when results are capped', async () => {
    const fifty = Array.from({ length: 50 }, (_, i) => tor(i.toString(16).padStart(40, '0'), `n${i}`))
    vi.stubGlobal('fetch', fakeAPI(url => url.startsWith('/api/search') ? Promise.resolve(okJSON(fifty)) : undefined))
    const { root, view } = mountOn({ query: 'many' })
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    expect(root.querySelector('figcaption')!.textContent).toContain('first 50')
    view.destroy()
  })
})

describe('chart text alternatives (#63)', () => {
  for (const section of ['network', 'torrents', 'crawler'] as const) {
    it(`gives every chart on the ${section} tab a name, a summary and a data table`, async () => {
      stubCanvas()
      vi.stubGlobal('fetch', fakeAPI())
      const { root, view } = mountOn({ section })
      await vi.waitFor(() => expect(root.querySelectorAll('.figure svg').length).toBeGreaterThan(3))
      const charts = [...root.querySelectorAll('.grid > .figure')].filter(f => f.querySelector('svg'))
      expect(charts.length).toBeGreaterThan(2)
      for (const f of charts) {
        const title = f.querySelector('h3')!.textContent!
        const svg = f.querySelector('svg[aria-label]')
        expect(svg?.getAttribute('aria-label'), title).toBe(title)
        expect(svg!.getAttribute('aria-description'), title).toBeTruthy()
        expect(f.querySelector('details table'), title).not.toBeNull()
      }
      view.destroy()
      vi.restoreAllMocks()
    })
  }
})

describe('stats refresh keeps the reader\'s state', () => {
  // A series API whose values change on every call when moving is true.
  function movingAPI() {
    let n = 0
    const moving = { on: false }
    const fn = vi.fn(async (input: string, _init?: RequestInit) => {
      const url = String(input)
      if (url.startsWith('/api/series/batch')) {
        if (moving.on) n++
        const metrics = new URL(url, 'http://x').searchParams.getAll('metric')
        return okJSON(metrics.map(m => ({ metric: m, points: [0, 60, 120].map(t => ({ t: 1000 + t, v: t + 1 + n }) ) })))
      }
      return okJSON({})
    })
    return { fn, moving }
  }

  it('leaves the DOM alone when a refresh brings the same data', async () => {
    vi.useFakeTimers()
    const { fn } = movingAPI()
    vi.stubGlobal('fetch', fn)
    const { root, view } = mountOn({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.figure svg')).not.toBeNull())
    const figure = root.querySelector('.figure')
    const details = root.querySelector('details') as HTMLDetailsElement
    details.open = true
    const calls = fn.mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    await vi.advanceTimersByTimeAsync(10)
    expect(fn.mock.calls.length).toBeGreaterThan(calls)
    expect(root.querySelector('.figure')).toBe(figure) // not replaced
    expect((root.querySelector('details') as HTMLDetailsElement).open).toBe(true)
    view.destroy()
  })

  it('keeps open data tables and focus when new data does replace the figures', async () => {
    vi.useFakeTimers()
    const { fn, moving } = movingAPI()
    vi.stubGlobal('fetch', fn)
    const { root, view } = mountOn({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.figure svg')).not.toBeNull())
    const figures = [...root.querySelectorAll('.figure')]
    const second = must(figures[1])
    const d = second.querySelector('details') as HTMLDetailsElement
    d.open = true
    const summary = must(d.querySelector('summary')) as HTMLElement
    summary.focus()
    expect(document.activeElement).toBe(summary)
    moving.on = true
    await vi.advanceTimersByTimeAsync(60_000)
    await vi.advanceTimersByTimeAsync(10)
    const after = [...root.querySelectorAll('.figure')]
    expect(after[1]).not.toBe(second) // really redrawn
    const d2 = must(after[1]).querySelector('details') as HTMLDetailsElement
    expect(d2.open).toBe(true)
    expect(after[0]!.querySelector('details')!.open).toBe(false)
    expect(document.activeElement).toBe(d2.querySelector('summary'))
    // a theme switch redraws from cache and keeps them too
    window.dispatchEvent(new Event('themechange'))
    const third = [...root.querySelectorAll('.figure')]
    expect((must(third[1]).querySelector('details') as HTMLDetailsElement).open).toBe(true)
    expect(document.activeElement).toBe(must(third[1]).querySelector('summary'))
    view.destroy()
  })

  it('shows a skeleton while loading', async () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))
    const { root, view } = mountOn({ section: 'crawler' })
    expect(root.querySelector('.skeleton[aria-busy="true"]')).not.toBeNull()
    expect(root.querySelector('.skeleton')!.textContent).toContain('loading…')
    view.destroy()
  })

  it('aborts the previous load when the tab changes', async () => {
    const signals: AbortSignal[] = []
    vi.stubGlobal('fetch', vi.fn((_u: string, init?: RequestInit) => { signals.push(init!.signal!); return new Promise<Response>(() => {}) }))
    const { root, view } = mountOn({ section: 'crawler' })
    expect(signals.length).toBeGreaterThan(0)
    const first = [...signals]
    ;[...root.querySelectorAll<HTMLButtonElement>('.stats-head button')].find(b => b.textContent === 'Network')!.click()
    expect(first.every(s => s.aborted)).toBe(true)
    view.destroy()
    expect(signals.every(s => s.aborted)).toBe(true)
  })

  it('shows an inline retry on failure, and retry loads again', async () => {
    let fail = true
    vi.stubGlobal('fetch', fakeAPI(() => (fail ? Promise.resolve(new Response('', { status: 500 })) : undefined)))
    const { root, view } = mountOn({ section: 'torrents' })
    await vi.waitFor(() => expect(root.querySelector('.load-failed')).not.toBeNull())
    expect(root.querySelector('.load-failed')!.textContent).toContain('Could not load stats')
    fail = false
    ;(root.querySelector('.load-failed button') as HTMLButtonElement).click()
    await vi.waitFor(() => expect(root.querySelector('.tlist li')).not.toBeNull())
    expect(root.querySelector('.load-failed')).toBeNull()
    view.destroy()
  })

  it('says how long to wait after a 429 with Retry-After', async () => {
    vi.stubGlobal('fetch', fakeAPI(() => Promise.resolve(new Response('', { status: 429, headers: { 'Retry-After': '30' } }))))
    const { root, view } = mountOn({ query: 'ubuntu' })
    await vi.waitFor(() => expect(root.querySelector('.load-failed')).not.toBeNull())
    expect(root.querySelector('.load-failed')!.textContent).toContain('Too many requests. Try again in 30 seconds.')
    view.destroy()
  })

  it('a 429 without Retry-After still gets a plain message', async () => {
    vi.stubGlobal('fetch', fakeAPI(() => Promise.resolve(new Response('', { status: 429 }))))
    const { root, view } = mountOn({ query: 'ubuntu' })
    await vi.waitFor(() => expect(root.querySelector('.load-failed')).not.toBeNull())
    expect(root.querySelector('.load-failed')!.textContent).toContain('Too many requests')
    view.destroy()
  })
})

describe('stats lists', () => {
  it('rows are buttons inside list items, and an unknown swarm shows a dash', async () => {
    const unknown = { ...tor(ihA, 'alpha'), seeders: 0, leechers: 0, scraped: false }
    vi.stubGlobal('fetch', fakeAPI(url => (url.startsWith('/api/search') ? Promise.resolve(okJSON([unknown, tor(ihB, 'beta')])) : undefined)))
    const { root, view } = mountOn({ query: 'x' })
    await vi.waitFor(() => expect(root.querySelectorAll('.tlist li').length).toBe(2))
    const li = must(root.querySelector('.tlist li'))
    expect(li.getAttribute('role')).toBeNull()
    const meta = must(li.querySelector('button .meta'))
    expect(meta.textContent).toContain('— seeders')
    expect(meta.textContent).not.toContain('0 seeders')
    expect(meta.querySelector('[title="swarm size unknown"]')).not.toBeNull()
    expect(must(root.querySelectorAll('.tlist li')[1]).textContent).toContain('3 seeders')
    // sorting by seeders puts unknown swarms last
    ;(root.querySelector('[data-sort="seeders"]') as HTMLButtonElement).click()
    expect(must(root.querySelector('.tlist .name')).textContent).toBe('beta')
    view.destroy()
  })
})

describe('timelapse, trends and boards', () => {
  const snap = (at: number, extra: object = {}) => ({ at, countries: [{ key: 'DE', label: 'Germany', count: 4 }], cities: [], asns: [{ key: 'AS1136', label: 'KPN B.V.', count: 5 }, { key: 'other', count: 2 }],
    clients: [], hosting: [], lifetime: [], latency: [], categories: [], extensions: [], sizes: [], fileCounts: [], swarms: [], words: [], ...extra })
  const times = [1_000_000, 1_000_300, 1_000_600]
  const api = (over: Record<string, unknown> = {}) => {
    const fetchFn = vi.fn(async (url: string) => {
      const u = new URL(url, 'http://x')
      if (u.pathname === '/api/snapshots') return okJSON({ times })
      if (u.pathname === '/api/distributions') return okJSON(snap(Number(u.searchParams.get('at')) || times[2]!))
      if (u.pathname === '/api/series/batch') return okJSON([])
      for (const [k, v] of Object.entries(over)) if (u.pathname + u.search === k || u.pathname === k) return okJSON(v)
      return okJSON({})
    })
    vi.stubGlobal('fetch', fetchFn)
    return fetchFn
  }
  const urls = (f: ReturnType<typeof api>) => f.mock.calls.map(c => String(c[0]))
  const mount = (opts: Parameters<typeof mountStats>[1]) => {
    stubCanvas()
    const root = document.createElement('div')
    document.body.append(root)
    return { root, view: mountStats(root, opts) }
  }
  const slider = (root: HTMLElement) => root.querySelector<HTMLInputElement>('.timelapse input[type=range]')!

  it('shows the snapshot at a linked time, by its exact stored time', async () => {
    const f = api()
    const { root, view } = mount({ at: 1_000_300 })
    await vi.waitFor(() => expect(slider(root).value).toBe('1'))
    expect(urls(f)).toContain('/api/distributions?at=1000300')
    expect(root.querySelector('.timelapse')!.hasAttribute('hidden')).toBe(false)
    expect(view.hash()).toBe('#stats&at=1000300')
    view.destroy()
  })
  it('treats the newest snapshot as live, and a time between snapshots as the one before it', async () => {
    api()
    const a = mount({ at: 1_000_600 })
    await vi.waitFor(() => expect(slider(a.root).value).toBe('2'))
    expect(a.view.hash()).toBe('#stats')
    a.view.destroy()
    const b = mount({ at: 1_000_450 })
    await vi.waitFor(() => expect(slider(b.root).value).toBe('1'))
    expect(b.view.hash()).toBe('#stats&at=1000300')
    b.view.destroy()
  })
  it('scrubbing fetches only the new snapshot and keeps the time series', async () => {
    const f = api()
    const { root, view } = mount({})
    await vi.waitFor(() => expect(slider(root).max).toBe('2'))
    await vi.waitFor(() => expect(root.querySelector('.figure')).not.toBeNull())
    const series = () => urls(f).filter(u => u.startsWith('/api/series/batch')).length
    const before = series()
    slider(root).value = '0'
    slider(root).dispatchEvent(new Event('input'))
    await vi.waitFor(() => expect(urls(f)).toContain('/api/distributions?at=1000000'), { timeout: 2000 })
    expect(series()).toBe(before)
    expect(view.hash()).toBe('#stats&at=1000000')
    view.destroy()
  })
  it('hides the timelapse on tabs without snapshot figures', async () => {
    api()
    const { root, view } = mount({ section: 'crawler' })
    await vi.waitFor(() => expect(root.querySelector('.grid')!.textContent).not.toContain('loading…'))
    expect(root.querySelector('.timelapse')!.hasAttribute('hidden')).toBe(true)
    view.destroy()
  })
  it('links each network bar and table row to its panel, and the "other" roll-up to none', async () => {
    api()
    const { root, view } = mount({})
    await vi.waitFor(() => expect(root.querySelector('a[href="#as=AS1136"]')).not.toBeNull())
    expect([...root.querySelectorAll('a[href^="#as="]')].every(a => a.getAttribute('href') === '#as=AS1136')).toBe(true)
    view.destroy()
  })
  it('puts a glossary link beside a figure title without changing the title', async () => {
    api()
    const { root, view } = mount({})
    await vi.waitFor(() => expect(root.querySelector('a.help[href="#learn/map"]')).not.toBeNull())
    const fig = root.querySelector('a.help[href="#learn/map"]')!.closest('.figure')!
    expect(fig.querySelector('h3')!.textContent).toBe('Where the network lives')
    view.destroy()
  })

  it('draws the trends: hourly categories, rising words, client share and the day/night heatmap', async () => {
    const latest = times[2]!
    const hourAt = (h: number) => Date.UTC(2026, 10, 20, h) / 1000
    const f = api({
      '/api/insights': { at: 1_000_600, hours: [{ t: 0, counts: { video: 3 } }, { t: 3600, counts: { audio: 1 } }, { t: 7200, counts: {} }], lifetimeBuckets: [], lifetimes: [], treemap: [] },
      '/api/history': { points: [
        { at: hourAt(2), clients: [{ key: 'lt', count: 3 }, { key: 'ut', count: 1 }], countries: [{ key: 'DE', label: 'Germany', count: 4 }] },
        { at: hourAt(14), clients: [{ key: 'lt', count: 2 }, { key: 'ut', count: 2 }], countries: [{ key: 'DE', label: 'Germany', count: 8 }] }] },
    })
    // The newest snapshot has an "arrival" word the earlier one lacks.
    f.mockImplementation(async (url: string) => {
      const u = new URL(url, 'http://x')
      if (u.pathname === '/api/snapshots') return okJSON({ times: [latest - 86_400, latest] })
      if (u.pathname === '/api/distributions') return okJSON(snap(Number(u.searchParams.get('at')) || latest, Number(u.searchParams.get('at')) ? { words: [{ key: 'old', count: 10 }] } : { words: [{ key: 'old', count: 10 }, { key: 'arrival', count: 10 }] }))
      if (u.pathname === '/api/insights') return okJSON({ at: 1_000_600, hours: [{ t: 0, counts: { video: 3 } }, { t: 3600, counts: { audio: 1 } }, { t: 7200, counts: {} }], lifetimeBuckets: [], lifetimes: [], treemap: [] })
      if (u.pathname === '/api/history') return okJSON({ points: [
        { at: hourAt(2), clients: [{ key: 'lt', count: 3 }, { key: 'ut', count: 1 }], countries: [{ key: 'DE', label: 'Germany', count: 4 }] },
        { at: hourAt(14), clients: [{ key: 'lt', count: 2 }, { key: 'ut', count: 2 }], countries: [{ key: 'DE', label: 'Germany', count: 8 }] }] })
      return okJSON({})
    })
    const { root, view } = mount({ section: 'trends' })
    await vi.waitFor(() => expect(root.querySelectorAll('.figure').length).toBeGreaterThanOrEqual(4))
    const titles = [...root.querySelectorAll('.figure > h3')].map(h3 => h3.textContent)
    expect(titles).toEqual(['New torrents per hour', 'Rising words', 'Client share over time', 'Follow the sun', 'Macro archive'])
    const rising = [...root.querySelectorAll('.figure')].find(x => x.querySelector('h3')!.textContent === 'Rising words')!
    expect(rising.textContent).toContain('arrival')
    expect(urls(f)).toContain(`/api/distributions?at=${latest - 86_400}`)
    expect(root.querySelector('.timelapse')!.hasAttribute('hidden')).toBe(true)
    view.destroy()
  })
  it('says the words need history when no old enough snapshot exists', async () => {
    api({ '/api/insights': { at: 1, hours: [], lifetimeBuckets: [], lifetimes: [], treemap: [] }, '/api/history': { points: [] } })
    const { root, view } = mount({ section: 'trends' })
    await vi.waitFor(() => expect(root.textContent).toContain('Needs about six hours of snapshots'))
    view.destroy()
  })

  it('shows the leaderboards as text and counts, and reloads for another window', async () => {
    const ih = 'a'.repeat(40)
    const board = (w: string) => ({ window: w,
      swarms: [{ infohash: ih, name: 'Big <b>swarm</b>', size: 1e9, files: 1, category: 'video', seeders: 40, leechers: 2, scraped: true, firstSeen: 1, lastSeen: 2 }],
      large: [], complaints: [{ category: 'video', count: 3, reasons: ['abuse', 'other'] }] })
    const f = api()
    f.mockImplementation(async (url: string) => {
      const u = new URL(url, 'http://x')
      if (u.pathname === '/api/leaderboards') return okJSON(board(u.searchParams.get('window') ?? ''))
      return okJSON({})
    })
    const { root, view } = mount({ section: 'boards' })
    await vi.waitFor(() => expect(root.querySelector('.tlist')).not.toBeNull())
    expect(urls(f)).toContain('/api/leaderboards?window=24h')
    expect(root.querySelector('b')).toBeNull()
    expect(root.textContent).toContain('Big <b>swarm</b>')
    const complaints = root.querySelector('.complaints')!
    expect(complaints.textContent).toContain('3 reports · video')
    expect(complaints.textContent).toContain('reported as abuse and other')
    expect(complaints.querySelector('button')).toBeNull()
    expect(complaints.textContent).not.toContain(ih)
    root.querySelector<HTMLButtonElement>('[data-window="48h"]')!.click()
    await vi.waitFor(() => expect(urls(f)).toContain('/api/leaderboards?window=48h'))
    await vi.waitFor(() => expect(root.querySelector('[data-window="48h"]')!.getAttribute('aria-pressed')).toBe('true'))
    view.destroy()
  })
})

describe('v2 observatory stats features', () => {
  const localCanvasStub = () => {
    const orig = HTMLCanvasElement.prototype.getContext
    const fake = (() => new Proxy({}, { get: (_t, k) => (k === 'canvas' ? document.createElement('canvas') : () => {}), set: () => true })) as unknown as typeof orig
    HTMLCanvasElement.prototype.getContext = fake
    return () => { HTMLCanvasElement.prototype.getContext = orig }
  }

  const jsonRes = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))

  it('renders editorial Dispatch and 24h Diff comparison table when earlier snapshot exists', async () => {
    const restoreCanvas = localCanvasStub()
    const nowAt = 1_700_090_000
    const prevAt = nowAt - 24 * 3600
    const mkSnap = (at: number, de: number) => ({
      at,
      countries: [{ key: 'DE', label: 'Germany', count: de }],
      cities: [],
      asns: [{ key: 'AS24940', label: 'Hetzner', count: de }],
      clients: [{ key: 'libtorrent', label: 'libtorrent', count: de }],
      hosting: [{ key: 'hosting', count: de }],
      lifetime: [],
      latency: [],
      categories: [{ key: 'video', count: de }],
      extensions: [],
      sizes: [],
      fileCounts: [],
      swarms: [],
      words: [{ key: 'ubuntu', count: 10 }],
    })
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url === '/api/snapshots') return jsonRes({ times: [prevAt, nowAt] })
      if (url === `/api/distributions?at=${prevAt}`) return jsonRes(mkSnap(prevAt, 100))
      if (url === '/api/distributions') return jsonRes(mkSnap(nowAt, 150))
      if (url.startsWith('/api/series/batch')) return jsonRes([{ metric: 'nodes_alive', points: [{ t: nowAt, v: 150 }] }])
      if (url === '/api/keyspace') return jsonRes({ at: nowAt, nodes: Array(360).fill(1), total: 360, mean: 1, cv: 0.1, skewScore: 12, hotSlices: [5] })
      return jsonRes({})
    }))
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, { section: 'network' })
    try {
      await vi.waitFor(() => {
        const diffBtn = [...root.querySelectorAll<HTMLButtonElement>('.stats-tools button')].find(b => b.textContent === 'Compare vs 24h ago')
        expect(diffBtn?.disabled).toBe(false)
      })
      const dispatch = root.querySelector('.dispatch')
      expect(dispatch?.textContent).toContain('+50.0% vs 24h ago')
      expect(dispatch?.textContent).toContain('keyspace skew 12/100')
      const diffBtn = [...root.querySelectorAll<HTMLButtonElement>('.stats-tools button')].find(b => b.textContent === 'Compare vs 24h ago')
      diffBtn?.click()
      expect(diffBtn?.getAttribute('aria-pressed')).toBe('true')
      expect(root.querySelector('.diff-bar .delta-up')?.textContent).toContain('+50.0%')
    } finally {
      view.destroy()
      root.remove()
      vi.unstubAllGlobals()
      restoreCanvas()
    }
  })

  it('renders all 8 protocol tab figures', async () => {
    const nowAt = 1_700_090_000
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url.startsWith('/api/series/batch')) {
        return jsonRes([
          { metric: 'bep42_pct', points: [{ t: nowAt, v: 64 }] },
          { metric: 'bep51_pct', points: [{ t: nowAt, v: 48 }] },
          { metric: 'queries_sent.ping', points: [{ t: nowAt, v: 12 }] },
          { metric: 'queries_received.ping', points: [{ t: nowAt, v: 8 }] },
        ])
      }
      if (url === '/api/ecosystem') {
        return jsonRes({
          at: nowAt, total: 200, bep42Pct: 64, bep51Pct: 48,
          clients: [{ key: 'libtorrent', count: 120, sharePct: 60, bep51Pct: 80, bep42Pct: 70, hostingPct: 25, lifetimes: [], countries: [{ key: 'DE', count: 40 }] }],
          exoticClients: [{ key: 'exotic', count: 8 }],
          compliance: [{ key: 'DE', label: 'Germany', count: 80, bep42Pct: 70, bep51Pct: 55, avgRttMs: 32 }],
          hostingLifetimes: { hosting: [2, 4, 6, 8, 10, 12], residential: [5, 4, 3, 2, 1, 1], unknown: [0, 0, 0, 0, 0, 0] },
          prefixLatency: [{ bits: 0, count: 100, p50Ms: 45, p90Ms: 120 }, { bits: 6, count: 40, p50Ms: 24, p90Ms: 70 }],
        })
      }
      if (url === '/api/referrals') {
        return jsonRes({
          at: nowAt, windowSeconds: 300, total: 25,
          nodes: [{ key: 'DE', label: 'Germany', lat: 51, lon: 10, count: 80 }, { key: 'US', label: 'United States', lat: 38, lon: -97, count: 60 }],
          flows: [{ from: 'DE', to: 'US', count: 15 }],
          hosting: [{ from: 'hosting', to: 'residential', count: 18 }],
        })
      }
      if (url === '/api/keyspace') return jsonRes({ at: nowAt, nodes: Array(360).fill(2), total: 720, mean: 2, cv: 0.05, skewScore: 5, hotSlices: [12] })
      if (url === '/api/insights') {
        return jsonRes({
          at: nowAt, hours: [], lifetimeBuckets: [], lifetimes: [], treemap: [],
          sources: [{ source: 'sample', count: 100, bytes: 1_000_000, avgSize: 10_000, avgSeeders: 5, avgLeechers: 1, categories: [{ key: 'video', count: 70 }] }],
        })
      }
      return jsonRes({})
    }))
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, { section: 'protocol' })
    try {
      await vi.waitFor(() => expect(root.querySelectorAll('.figure').length).toBe(8))
      const titles = [...root.querySelectorAll('.figure > h3')].map(h3 => h3.textContent)
      expect(titles).toEqual([
        'Inbound vs outbound queries',
        'BEP 42 and BEP 51 compliance',
        'Client ecosystem',
        'Cross-border referral flows',
        'Keyspace uniformity',
        'Hosting vs residential lifetime',
        'XOR distance vs latency',
        'Discovery sources',
      ])
      expect(root.textContent).toContain('Uniformity skew 5/100')
    } finally {
      view.destroy()
      root.remove()
      vi.unstubAllGlobals()
    }
  })

  it('switches macro archive window on Trends tab and submits advanced search filters', async () => {
    const archiveUrls: string[] = []
    const searchUrls: string[] = []
    const nowAt = 1_700_090_000
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url.startsWith('/api/archive')) archiveUrls.push(url)
      if (url.startsWith('/api/search')) searchUrls.push(url)
      if (url === '/api/insights') return jsonRes({ at: nowAt, hours: [], lifetimeBuckets: [], lifetimes: [], treemap: [] })
      if (url === '/api/history') return jsonRes({ points: [] })
      if (url === '/api/distributions') return jsonRes({ at: nowAt, countries: [], cities: [], asns: [], clients: [], hosting: [], lifetime: [], latency: [], categories: [], extensions: [], sizes: [], fileCounts: [], swarms: [], words: [{ key: 'ubuntu', count: 1 }] })
      if (url === '/api/snapshots') return jsonRes({ times: [nowAt] })
      if (url.startsWith('/api/archive')) {
        const days = url.includes('90') ? 90 : 30
        return jsonRes({ days, rollups: [{ day: '2026-11-20', nodesAlivePeak: 1000, nodesAliveAvg: 800, nodesSeenAvg: 3000, torrentsIndexed: 100, bytesIndexed: 1e9, queriesPerSecAvg: 10, responseRateAvg: 0.7, bep51Pct: 40, bep42Pct: 60, topCountries: [], topClients: [], topCategories: [] }] })
      }
      if (url.startsWith('/api/search')) return jsonRes([])
      return jsonRes({})
    }))
    const nav = vi.fn()
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, { section: 'trends', onNavigate: nav })
    try {
      await vi.waitFor(() => expect(root.querySelector('[data-archive="90"]')).not.toBeNull())
      expect(archiveUrls).toContain('/api/archive?days=30')
      const btn90 = root.querySelector<HTMLButtonElement>('[data-archive="90"]')
      btn90?.click()
      await vi.waitFor(() => expect(archiveUrls).toContain('/api/archive?days=90'))

      view.search('linux')
      await vi.waitFor(() => expect(root.querySelector('.search-filters')).not.toBeNull())
      const extInput = root.querySelector<HTMLInputElement>('.search-filters input[type="text"]')
      const minSel = root.querySelectorAll<HTMLSelectElement>('.search-filters select')[0]
      const scrapedCb = root.querySelector<HTMLInputElement>('.search-filters input[type="checkbox"]')
      if (extInput) extInput.value = '.iso'
      if (minSel) minSel.value = String(100 * 1024 * 1024)
      if (scrapedCb) scrapedCb.checked = true
      root.querySelector<HTMLFormElement>('.search-filters')?.dispatchEvent(new Event('submit', { cancelable: true }))
      await vi.waitFor(() => expect(searchUrls.some(u => u.includes('ext=iso') && u.includes('min_size=104857600') && u.includes('scraped=1'))).toBe(true))
      expect(nav).toHaveBeenLastCalledWith('#search=linux&ext=iso&min=104857600&scraped=1', 'push')
    } finally {
      view.destroy()
      root.remove()
      vi.unstubAllGlobals()
    }
  })
})
