// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Store } from '../store'
import type { GraphNode } from '../types'
import { SPACE_SIZE, buildArrays, hexToRGBA, palette } from './graph-model'
import { must } from '../must'

// A stand-in for cosmos.gl: WebGL is not available under jsdom. Each test
// sets how the device comes up through nextReady.
let nextReady: Promise<void> = Promise.resolve()
// The simulation calls the last Graph made, in order.
let simCalls: string[] = []
// Buffer uploads (positions, links, colours) across all Graphs.
let uploads = 0
// When set, the next Graph constructor throws it.
let ctorThrows: Error | null = null
vi.mock('@cosmos.gl/graph', () => ({
  Graph: class {
    ready = nextReady
    isReady = false
    isSimulationRunning = false
    constructor() { if (ctorThrows) throw ctorThrows; simCalls = []; this.ready.then(() => { this.isReady = true }, () => {}) }
    setConfigPartial() {}
    getPointPositions() { return [] }
    setPointPositions() { uploads++ }
    setLinks() { uploads++ }
    setPointColors() { uploads++ }
    render() {}
    start() { simCalls.push('start'); this.isSimulationRunning = true }
    pause() { simCalls.push('pause'); this.isSimulationRunning = false }
    unpause() { simCalls.push('unpause'); this.isSimulationRunning = true }
    step() { simCalls.push('step') }
    destroy() {}
  },
}))

afterEach(() => { vi.unstubAllGlobals(); ctorThrows = null })
const stubMedia = () => vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))

const n = (id: string, client = 'libtorrent 2.0', country = 'DE'): GraphNode => ({ id, angle: 0, country, asOrg: 'X', client })

describe('graph-model', () => {
  it('keeps previous positions, drops dangling edges', () => {
    const prev = new Map<string, [number, number]>([['a', [10, 20]]])
    const out = buildArrays([n('a'), n('b')], [['a', 'b'], ['a', 'zzz']], prev, () => [1, 0, 0, 1])
    expect(out.ids).toEqual(['a', 'b'])
    expect([must(out.positions[0]), must(out.positions[1])]).toEqual([10, 20])
    expect(Array.from(out.links)).toEqual([0, 1])
    expect(out.colors.length).toBe(8)
    // new node b is placed near its linked neighbour a
    expect(Math.hypot(must(out.positions[2]) - 10, must(out.positions[3]) - 20)).toBeLessThan(60)
  })
  it('spawns unlinked nodes around the centre gravity pulls toward (spaceSize / 2)', () => {
    const nodes = Array.from({ length: 200 }, (_, i) => n('u' + i))
    const out = buildArrays(nodes, [], new Map(), () => [0, 0, 0, 1])
    let sx = 0, sy = 0
    for (let i = 0; i < nodes.length; i++) { sx += must(out.positions[i * 2]); sy += must(out.positions[i * 2 + 1]) }
    const c = SPACE_SIZE / 2
    expect(Math.abs(sx / nodes.length - c)).toBeLessThan(SPACE_SIZE * 0.05)
    expect(Math.abs(sy / nodes.length - c)).toBeLessThan(SPACE_SIZE * 0.05)
  })
  it('palette colours the six most common keys', () => {
    const nodes = ['A', 'A', 'A', 'B', 'B', 'C', 'D', 'E', 'F', 'G', 'H'].map((c, i) => n('n' + i, c))
    const p = palette(nodes, 'client', ['#111111', '#222222', '#333333', '#444444', '#555555', '#666666'], '#999999')
    expect(p.legend.map(l => l.key)).toEqual(['A', 'B', 'C', 'D', 'E', 'F', 'other'])
    expect(p.colorOf(must(nodes[0]))).toEqual(hexToRGBA('#111111'))
    expect(p.colorOf(n('x', 'H'))).toEqual(hexToRGBA('#999999'))
  })
  it('hexToRGBA', () => {
    expect(hexToRGBA('#ff8000', 0.5)).toEqual([1, 128 / 255, 0, 0.5])
  })
})

describe('mountGraph', () => {
  it('TestGraphFallback: shows a fallback without WebGL', async () => {
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const onRing = vi.fn()
    const lens = mountGraph(root, new Store(), { onRing, hasWebGL: () => false })
    expect(root.textContent).toContain('needs WebGL')
    root.querySelector('button')!.click()
    expect(onRing).toHaveBeenCalled()
    lens.destroy()
    expect(root.childElementCount).toBe(0)
  })
  it('falls back when the WebGL device fails to come up after construction', async () => {
    stubMedia()
    nextReady = Promise.reject(new Error('no device'))
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const onRing = vi.fn()
    const lens = mountGraph(root, new Store(), { onRing, hasWebGL: () => true })
    await vi.waitFor(() => expect(root.textContent).toContain('needs WebGL'))
    expect(root.querySelector('.graph')).toBeNull()
    root.querySelector('button')!.click()
    expect(onRing).toHaveBeenCalled()
    lens.destroy()
    expect(root.childElementCount).toBe(0)
  })
  it('keeps the focused colour toggle across rebuilds (#21)', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    vi.useFakeTimers()
    try {
      const { mountGraph } = await import('./graph')
      const root = document.createElement('div')
      document.body.append(root)
      const store = new Store()
      const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
      const btn = root.querySelector('.graph-legend button') as HTMLButtonElement
      btn.focus()
      expect(document.activeElement).toBe(btn)
      vi.advanceTimersByTime(4100)
      expect(root.querySelector('.graph-legend button')).toBe(btn)
      expect(document.activeElement).toBe(btn)
      btn.click()
      expect(btn.textContent).toBe('colour: country')
      expect(root.querySelector('.graph-legend button')).toBe(btn)
      expect(document.activeElement).toBe(btn)
      store.setStatus('polling')
      vi.advanceTimersByTime(2100)
      expect(root.textContent).toContain('needs a live connection')
      expect(document.activeElement).toBe(btn)
      lens.destroy()
      root.remove()
    } finally { vi.useRealTimers() }
  })
  it('with reduced motion, lays the graph out offscreen instead of animating it (#64)', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('reduce'), addEventListener() {}, removeEventListener() {} }))
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const store = new Store()
    store.state.nodes.set('a', n('a'))
    store.state.nodes.set('b', n('b'))
    const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
    expect(simCalls[0]).toBe('start')
    expect(simCalls[1]).toBe('pause')
    expect(simCalls.filter(c => c === 'step').length).toBeGreaterThanOrEqual(100)
    expect(simCalls).not.toContain('unpause')
    lens.destroy()
  })
  it('without reduced motion, animates the first layout', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const store = new Store()
    store.state.nodes.set('a', n('a'))
    const lens = mountGraph(document.createElement('div'), store, { onRing: () => {}, hasWebGL: () => true })
    expect(simCalls).toEqual(['start'])
    lens.destroy()
  })
  it('leaves nothing in the page when the Graph constructor throws, and shows the fallback', async () => {
    stubMedia()
    ctorThrows = new Error('webgl context lost')
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const onRing = vi.fn()
    const lens = mountGraph(root, new Store(), { onRing, hasWebGL: () => true })
    expect(root.querySelector('.graph, .graph-tip, .graph-legend')).toBeNull()
    expect(root.textContent).toContain('needs WebGL')
    root.querySelector('button')!.click()
    expect(onRing).toHaveBeenCalled()
    lens.destroy()
    expect(root.childElementCount).toBe(0)
  })
  it('with reduced motion, only the first layout is settled synchronously', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('reduce'), addEventListener() {}, removeEventListener() {} }))
    nextReady = Promise.resolve()
    vi.useFakeTimers()
    try {
      const { mountGraph } = await import('./graph')
      const store = new Store()
      store.state.nodes.set('a', n('a'))
      const lens = mountGraph(document.createElement('div'), store, { onRing: () => {}, hasWebGL: () => true })
      expect(simCalls.filter(c => c === 'step').length).toBeGreaterThan(0)
      simCalls.length = 0
      store.state.nodes.set('b', n('b'))
      store.graphVersion++
      vi.advanceTimersByTime(2100)
      expect(simCalls).toEqual([]) // no re-heat, no synchronous steps
      lens.destroy()
    } finally { vi.useRealTimers() }
  })
  it('marks the colour toggle pressed and announces the legend once per mode', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const lens = mountGraph(root, new Store(), { onRing: () => {}, hasWebGL: () => true })
    const btn = root.querySelector('.graph-legend button') as HTMLButtonElement
    const live = root.querySelector('[aria-live]') as HTMLElement
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    expect(live.textContent).toContain('coloured by client')
    btn.click()
    expect(btn.getAttribute('aria-pressed')).toBe('true')
    expect(live.textContent).toContain('coloured by country')
    lens.destroy()
  })
  it('says the graph needs a live connection while polling', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    const store = new Store()
    store.setStatus('polling')
    const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
    expect(root.textContent).toContain('needs a live connection')
    lens.destroy()
    expect(root.childElementCount).toBe(0)
  })
})

describe('graph rebuilds (#53)', () => {
  it('uploads no buffers while nothing changed, and does once the graph does', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    vi.useFakeTimers()
    try {
      const { mountGraph } = await import('./graph')
      const root = document.createElement('div')
      const store = new Store()
      store.apply({ type: 'state', at: 1, kpi: { nodesAlive: 0, nodesSeen48h: 0, torrentsInWindow: 0, bytesIndexed: 0, queriesPerSec: 0, responseRate: 0, funnel: { discovered: 0, fetched: 0, failed: 0 } },
        spark: { queries: [], discovered: [], responseRate: [] }, ring: { slices: [], chords: [], ticks: [] }, graph: { nodes: [n('a'), n('b')], edges: [['a', 'b']] }, feed: [] }, 0)
      const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
      const after = uploads
      expect(after).toBeGreaterThan(0)
      vi.advanceTimersByTime(10_000)
      expect(uploads).toBe(after)
      store.state.nodes.set('c', n('c'))
      store.graphVersion++
      vi.advanceTimersByTime(2_000)
      expect(uploads).toBeGreaterThan(after)
      const again = uploads
      ;(root.querySelector('.graph-legend button') as HTMLButtonElement).click()
      expect(uploads).toBeGreaterThan(again) // a colour switch redraws
      lens.destroy()
    } finally { vi.useRealTimers() }
  })
})

describe('network explorer in the graph', () => {
  it('lists the busiest networks on screen and opens that network panel from the picker', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    document.body.append(root)
    const store = new Store()
    store.state.ready = true
    const mk = (id: string, asOrg: string): GraphNode => ({ id, angle: 0, country: 'DE', asOrg, client: 'lt' })
    for (const nd of [mk('a', 'Hetzner Online GmbH'), mk('b', 'Hetzner Online GmbH'), mk('c', 'KPN B.V.'), mk('d', '<img src=x>')]) store.state.nodes.set(nd.id, nd)
    store.graphVersion++
    const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
    const sel = root.querySelector<HTMLSelectElement>('.graph-legend select')!
    const opts = [...sel.options].map(o => o.value)
    expect(opts[0]).toBe('')
    expect(opts[1]).toBe('Hetzner Online GmbH')
    expect(opts).toContain('KPN B.V.')
    expect(root.querySelector('img')).toBeNull()
    sel.value = 'KPN B.V.'
    sel.dispatchEvent(new Event('change'))
    expect(location.hash).toBe('#as=KPN%20B.V.')
    expect(sel.value).toBe('')
    expect(root.querySelector('.graph-legend a.help[href="#learn/networks"]')).not.toBeNull()
    lens.destroy()
    root.remove()
    location.hash = ''
  })
  it('supports hosting colour mode, freeze toggle and focus filter', async () => {
    stubMedia()
    nextReady = Promise.resolve()
    const { mountGraph } = await import('./graph')
    const root = document.createElement('div')
    document.body.append(root)
    const store = new Store()
    store.state.nodes.set('a', { id: 'a', angle: 0, country: 'DE', asOrg: 'Hetzner', client: 'lt', hosting: true })
    store.state.nodes.set('b', { id: 'b', angle: 1, country: 'US', asOrg: 'Comcast', client: 'ut', hosting: false })
    store.graphVersion++
    const lens = mountGraph(root, store, { onRing: () => {}, hasWebGL: () => true })
    const buttons = [...root.querySelectorAll('.graph-legend button')]
    const modeBtn = buttons[0] as HTMLButtonElement
    const freezeBtn = buttons[1] as HTMLButtonElement
    modeBtn.click()
    expect(modeBtn.textContent).toBe('colour: country')
    modeBtn.click()
    expect(modeBtn.textContent).toBe('colour: hosting')
    freezeBtn.click()
    expect(freezeBtn.textContent).toBe('▶ live')
    expect(simCalls).toContain('pause')
    const filterSel = root.querySelector<HTMLSelectElement>('select.graph-filter')!
    expect([...filterSel.options].some(o => o.value === 'c:lt')).toBe(true)
    lens.destroy()
    root.remove()
  })
})
