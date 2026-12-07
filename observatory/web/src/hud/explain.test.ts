// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { activityLabel } from '../lenses/ring-math'
import { Store } from '../store'
import type { Frame } from '../types'
import { mountHud } from './hud'
import { must } from '../must'

afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren() })

const frame = (): Frame => ({
  type: 'state', at: 1, graph: { nodes: [], edges: [] }, feed: [],
  kpi: { nodesAlive: 10, nodesSeen48h: 20, torrentsInWindow: 5, bytesIndexed: 1e9, queriesPerSec: 3, responseRate: 0.5, funnel: { discovered: 1000, fetched: 30, failed: 70 } },
  spark: { queries: [], discovered: [], responseRate: [] }, ring: { slices: [], chords: [], ticks: [] },
})

function setup(snapshot: unknown = {}) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(snapshot), { status: 200 })))
  const app = document.createElement('div')
  document.body.append(app)
  const store = new Store()
  store.apply(frame(), Date.now())
  mountHud(app, store, { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() })
  return app
}

describe('HUD explains its numbers (#59)', () => {
  it('shows the hashes found but not fetched as their own funnel row', () => {
    const app = setup()
    const cells = [...app.querySelectorAll('.funnel > span')].map(s => s.textContent)
    const at = cells.indexOf('not fetched')
    expect(at).toBeGreaterThan(-1)
    expect(cells[at + 1]).toBe('900')
  })
  it('defines every KPI and funnel row in a disclosure reachable from the HUD', () => {
    const app = setup()
    const defs = app.querySelector('.kpis details.defs') as HTMLDetailsElement
    expect(defs.querySelector('summary')).not.toBeNull()
    const terms = [...defs.querySelectorAll('dt')].map(d => d.textContent)
    for (const t of ['nodes alive', 'torrents · 48h', 'queries / s', 'bytes indexed', 'found', 'fetched', 'failed', 'not fetched']) {
      expect(terms, t).toContain(t)
      const dd = defs.querySelectorAll('dd')[terms.indexOf(t)]
      expect(must(dd?.textContent).length, t).toBeGreaterThan(20)
    }
  })
  it('says how old the network snapshot is', async () => {
    const app = setup({ at: Math.floor(Date.now() / 1000) - 180, countries: [{ key: 'DE', label: 'Germany', count: 3 }] })
    await vi.waitFor(() => expect(app.querySelector('.tabs .snap-age')!.textContent).toContain('3m ago'))
  })
  it('labels ring activity relative to the busiest slice', () => {
    expect(activityLabel(255)).toBe('activity 100% of the busiest slice')
    expect(activityLabel(127.5)).toBe('activity 50% of the busiest slice')
    expect(activityLabel(0)).toBe('no activity')
  })
})

describe('connection status (#65)', () => {
  it('rewrites its live region only when the connection state changes', () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
      const app = document.createElement('div')
      document.body.append(app)
      const store = new Store()
      store.setStatus('live')
      mountHud(app, store, { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() })
      const status = app.querySelector('[role=status].status') as HTMLElement
      const mo = new MutationObserver(() => {})
      mo.observe(status, { childList: true, characterData: true, subtree: true })
      for (let i = 0; i < 4; i++) { store.apply(frame(), Date.now()); vi.advanceTimersByTime(300) }
      expect(mo.takeRecords()).toEqual([])
      store.setStatus('polling')
      vi.advanceTimersByTime(300)
      expect(mo.takeRecords().length).toBeGreaterThan(0)
      expect(status.textContent).toContain('polling')
      for (let i = 0; i < 4; i++) { store.apply(frame(), Date.now()); vi.advanceTimersByTime(300) }
      expect(mo.takeRecords()).toEqual([])
      mo.disconnect()
    } finally { vi.useRealTimers() }
  })
})
