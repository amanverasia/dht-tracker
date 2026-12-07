// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { must } from './must'

// main.ts wires everything at import time, so each test resets the module
// registry, sets the URL, and imports it fresh. The views and the network
// are replaced by recorders: what is under test is the routing.
const ih = 'ab'.repeat(20)
const retry = vi.fn()

vi.mock('./live', () => ({ connect: vi.fn(() => ({ stop() {}, retry })) }))
vi.mock('./lenses/ring', () => ({ mountRing: vi.fn(() => ({ destroy: vi.fn(), key: () => undefined, apply: vi.fn() })) }))
vi.mock('./overlays/open', () => ({ openOverlay: vi.fn(async () => {}) }))
vi.mock('./lenses/graph', () => ({ mountGraph: vi.fn(() => ({ destroy: vi.fn() })) }))
vi.mock('./hud/hud', () => ({ mountHud: vi.fn(() => ({ setLens: vi.fn(), hideHint: vi.fn() })) }))
vi.mock('./hud/detail', () => ({ openDetail: vi.fn(async () => {}) }))
vi.mock('./about', () => ({ openAbout: vi.fn() }))
vi.mock('./views/stats', () => ({
  mountStats: vi.fn((_root: HTMLElement, opts: { section?: string }) => ({
    search: vi.fn(), apply: vi.fn(), hash: () => `#stats${opts.section ? '/' + opts.section : ''}`, destroy: vi.fn(),
  })),
}))

const tick = () => new Promise<void>(r => setTimeout(r, 5))

async function boot(url: string) {
  vi.resetModules()
  vi.clearAllMocks()
  document.body.replaceChildren()
  const app = document.createElement('div')
  app.id = 'app'
  document.body.append(app)
  history.replaceState(null, '', url)
  await import('./main')
  await tick()
  return {
    ring: await import('./lenses/ring'), graph: await import('./lenses/graph'), stats: await import('./views/stats'),
    detail: await import('./hud/detail'), overlays: await import('./overlays/open'), about: await import('./about'), hud: await import('./hud/hud'), live: await import('./live'),
  }
}
// go moves the URL the way a link or Back does, then lets main follow it.
async function go(url: string, events: ('popstate' | 'hashchange')[] = ['popstate']) {
  history.pushState(null, '', url)
  for (const e of events) window.dispatchEvent(e === 'popstate' ? new PopStateEvent('popstate') : new HashChangeEvent('hashchange'))
  await tick()
}

// Each import of main.ts adds window listeners; drop them between tests so an
// earlier boot does not answer a later test's navigation.
const added: [string, EventListenerOrEventListenerObject][] = []
const realAdd = window.addEventListener.bind(window)

beforeEach(() => {
  window.addEventListener = ((type: string, fn: EventListenerOrEventListenerObject, o?: boolean | AddEventListenerOptions) => {
    if (type === 'popstate' || type === 'hashchange' || type === 'keydown') added.push([type, fn])
    realAdd(type, fn, o)
  }) as typeof window.addEventListener
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  try { localStorage.clear() } catch { /* ignore */ }
  retry.mockClear()
})
afterEach(() => {
  for (const [t, f] of added.splice(0)) window.removeEventListener(t, f)
  window.addEventListener = realAdd as typeof window.addEventListener
  delete document.documentElement.dataset.kiosk
  vi.unstubAllGlobals(); history.replaceState(null, '', '/'); document.title = ''
})

describe('main routing', () => {
  it('starts on the ring at the bare URL', async () => {
    const m = await boot('/')
    expect(m.ring.mountRing).toHaveBeenCalledTimes(1)
    expect(m.graph.mountGraph).not.toHaveBeenCalled()
    expect(document.title).toContain('watching the BitTorrent Mainline DHT')
  })

  it('starts on the view named in the URL, with its Stats tab and range', async () => {
    const m = await boot('/#stats/torrents&range=6h')
    expect(m.ring.mountRing).not.toHaveBeenCalled()
    const call = must(vi.mocked(m.stats.mountStats).mock.calls[0])
    expect(call[1]).toMatchObject({ section: 'torrents', range: '6h' })
    expect(document.title).toBe('Torrents · Stats · Estudely DHT Tracker')
  })

  it('opens the torrent in a #t= link as a deep link', async () => {
    const m = await boot('/#t=' + ih)
    expect(m.detail.openDetail).toHaveBeenCalledTimes(1)
    expect(vi.mocked(m.detail.openDetail).mock.calls[0]![0]).toBe(ih)
    expect(vi.mocked(m.detail.openDetail).mock.calls[0]![1]).toMatchObject({ deepLink: true })
  })

  it('opens About for #about', async () => {
    const m = await boot('/#about')
    expect(m.about.openAbout).toHaveBeenCalledTimes(1)
  })

  it('popstate to #graph switches to the graph, and the title follows', async () => {
    const m = await boot('/')
    await go('/#graph')
    expect(m.graph.mountGraph).toHaveBeenCalledTimes(1)
    expect(document.title).toBe('Graph · Estudely DHT Tracker')
    await go('/')
    expect(m.ring.mountRing).toHaveBeenCalledTimes(2) // back to the bare URL means the ring
    expect(document.title).toContain('watching the BitTorrent Mainline DHT')
  })

  it('follows a navigation once even when both hashchange and popstate fire', async () => {
    const m = await boot('/')
    await go('/#graph', ['popstate', 'hashchange'])
    expect(m.graph.mountGraph).toHaveBeenCalledTimes(1)
  })

  it('a #t= link followed later opens that torrent over the current view', async () => {
    const m = await boot('/#graph')
    await go('/#t=' + ih)
    expect(m.detail.openDetail).toHaveBeenCalledTimes(1)
    expect(m.graph.mountGraph).toHaveBeenCalledTimes(1) // the view underneath stays
    expect(document.title).not.toContain('Torrent')
  })

  it('moving within Stats tells the mounted view instead of remounting it', async () => {
    const m = await boot('/#stats')
    const view = vi.mocked(m.stats.mountStats).mock.results[0]!.value as { apply: ReturnType<typeof vi.fn> }
    await go('/#search=ubuntu')
    expect(m.stats.mountStats).toHaveBeenCalledTimes(1)
    expect(view.apply).toHaveBeenCalledWith({ lens: 'stats', query: 'ubuntu' })
  })

  it('wires the HUD\'s Retry now to the connection', async () => {
    const m = await boot('/')
    const cb = vi.mocked(m.hud.mountHud).mock.calls[0]![2] as { onRetry: () => void }
    cb.onRetry()
    expect(retry).toHaveBeenCalledTimes(1)
  })
})

describe('main routing: overlays, timelapse and ring keys', () => {
  it('opens the node page, the glossary and a network panel from a deep link, over the remembered view', async () => {
    for (const [url, want] of [['/#node', { kind: 'node' }], ['/#learn/bep-33', { kind: 'learn', topic: 'bep-33' }], ['/#as=AS1136', { kind: 'as', id: 'AS1136' }]] as const) {
      const m = await boot(url)
      expect(m.overlays.openOverlay).toHaveBeenCalledTimes(1)
      expect(vi.mocked(m.overlays.openOverlay).mock.calls[0]![0]).toEqual(want)
      expect(m.ring.mountRing).toHaveBeenCalledTimes(1) // the view underneath is the ring
    }
  })
  it('titles the page for the overlay, and puts the view URL back when a deep link closes', async () => {
    const m = await boot('/#node')
    expect(document.title).toBe('About this node · Estudely DHT Tracker')
    const hooks = vi.mocked(m.overlays.openOverlay).mock.calls[0]![1]
    hooks.onClose()
    expect(location.hash).toBe('')
    expect(document.title).toContain('watching the BitTorrent Mainline DHT')
  })
  it('a link followed later opens the overlay without remounting the view, and closing steps back', async () => {
    const m = await boot('/#graph')
    await go('/#as=AS1')
    expect(m.overlays.openOverlay).toHaveBeenCalledTimes(1)
    expect(m.graph.mountGraph).toHaveBeenCalledTimes(1)
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    vi.mocked(m.overlays.openOverlay).mock.calls[0]![1].onClose()
    expect(back).toHaveBeenCalledTimes(1)
    back.mockRestore()
  })
  it('does not rewrite the URL when a view finishes loading under an overlay', async () => {
    const m = await boot('/#as=AS1136')
    expect(location.hash).toBe('#as=AS1136')
    expect(m.overlays.openOverlay).toHaveBeenCalledTimes(1)
  })
  it('starts Stats at a linked snapshot time', async () => {
    const m = await boot('/#stats/network&at=1800000000')
    expect(must(vi.mocked(m.stats.mountStats).mock.calls[0])[1]).toMatchObject({ section: 'network', at: 1800000000 })
  })
  it('starts the ring with a linked infohash highlighted, and hands a later one to the mounted ring', async () => {
    const m = await boot(`/#ring&key=${ih}`)
    expect(must(vi.mocked(m.ring.mountRing).mock.calls[0])[2]).toMatchObject({ key: ih })
    const view = vi.mocked(m.ring.mountRing).mock.results[0]!.value as { apply: ReturnType<typeof vi.fn> }
    const other = 'cd'.repeat(20)
    await go(`/#ring&key=${other}`)
    expect(view.apply).toHaveBeenCalledWith(other)
    expect(m.ring.mountRing).toHaveBeenCalledTimes(1)
  })
  it('writes the looked-up infohash into the URL, without adding history', async () => {
    const m = await boot('/')
    const opts = must(vi.mocked(m.ring.mountRing).mock.calls[0])[2] as { onKey: (k: string | undefined) => void }
    const length = history.length
    opts.onKey(ih)
    expect(location.hash).toBe(`#ring&key=${ih}`)
    opts.onKey(undefined)
    expect(location.hash).toBe('#ring')
    expect(history.length).toBe(length)
  })
  it('opens #country= and #api overlays and toggles kiosk with f / Escape', async () => {
    for (const [url, want] of [['/#country=de', { kind: 'country', code: 'DE' }], ['/#api', { kind: 'api' }]] as const) {
      const m = await boot(url)
      expect(vi.mocked(m.overlays.openOverlay).mock.calls[0]![0]).toEqual(want)
    }
    await boot('/#ring')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'f', bubbles: true }))
    expect(document.documentElement.dataset.kiosk).toBe('true')
    expect(location.hash).toBe('#ring&kiosk=1')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(document.documentElement.dataset.kiosk).toBeUndefined()
  })
  it('switching directly from one overlay to another does not bounce back via history.back', async () => {
    const m = await boot('/#stats')
    await go('/#country=DE')
    const back = vi.spyOn(history, 'back').mockImplementation(() => {})
    await go('/#as=AS24940')
    expect(m.overlays.openOverlay).toHaveBeenCalledTimes(2)
    expect(location.hash).toBe('#as=AS24940')
    vi.mocked(m.overlays.openOverlay).mock.calls[0]![1].onClose()
    expect(back).not.toHaveBeenCalled()
    expect(location.hash).toBe('#as=AS24940')
    back.mockRestore()
  })
  it('deduplicates repeated popstate/hashchange deliveries for the same open overlay', async () => {
    const m = await boot('/')
    await go('/#wire', ['popstate'])
    await go('/#wire', ['hashchange'])
    expect(m.overlays.openOverlay).toHaveBeenCalledTimes(1)
    must(vi.mocked(m.overlays.openOverlay).mock.calls[0])[1].onClose()
    await go('/#wire', ['hashchange'])
    expect(m.overlays.openOverlay).toHaveBeenCalledTimes(2)
  })
})
