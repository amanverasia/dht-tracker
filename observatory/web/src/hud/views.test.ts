// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Store } from '../store'
import { mountHud } from './hud'

afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren(); try { localStorage.clear() } catch { /* ignore */ } })

function setup(initial: 'ring' | 'graph' | 'stats' = 'ring') {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
  ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
  const app = document.createElement('div')
  document.body.append(app)
  const onLens = vi.fn()
  const hud = mountHud(app, new Store(), { lens: () => initial, onLens, onSearch: vi.fn(), onAbout: vi.fn() })
  return { app, hud, onLens, el: app.querySelector('.hud') as HTMLElement }
}

describe('HUD views', () => {
  it('offers Ring, Graph and Stats as views, with no separate deep-stats button', () => {
    const { app, onLens } = setup()
    const buttons = [...app.querySelectorAll('.topbar button')].map(b => b.textContent)
    expect(buttons).toEqual(expect.arrayContaining(['◯ Ring', '✳ Graph', '▤ Stats']))
    expect(app.querySelector('.deep-btn')).toBeNull()
    expect([...app.querySelectorAll('.sheetbar button')].map(b => b.textContent).some(t => t?.startsWith('Stats'))).toBe(false)
    ;[...app.querySelectorAll<HTMLButtonElement>('.topbar button')].find(b => b.textContent === '▤ Stats')!.click()
    expect(onLens).toHaveBeenCalledWith('stats')
  })
  it('marks the active view so the floating panels hide in Stats', () => {
    const { app, hud, el } = setup()
    expect(el.dataset.lens).toBe('ring')
    hud.setLens('stats')
    expect(el.dataset.lens).toBe('stats')
    const pressed = [...app.querySelectorAll('.topbar button[aria-pressed="true"]')].map(b => b.textContent)
    expect(pressed).toEqual(['▤ Stats'])
    hud.setLens('graph')
    expect(el.dataset.lens).toBe('graph')
  })
})

describe('About entry points', () => {
  it('has an About button, and a first-visit hint until dismissed', () => {
    let r = setup()
    expect([...r.app.querySelectorAll('.topbar button')].some(b => b.textContent === '? About')).toBe(true)
    const hint = r.app.querySelector('.hint')
    expect(hint).not.toBeNull()
    ;(hint!.querySelector('.close') as HTMLButtonElement).click()
    expect(r.app.querySelector('.hint')).toBeNull()
    document.body.replaceChildren()
    r = setup()
    expect(r.app.querySelector('.hint')).toBeNull() // remembered
  })
  it('puts the first-visit hint in the top bar, in flow, so it never covers content (#6)', () => {
    const { app } = setup('stats')
    const hint = app.querySelector('.hint') as HTMLElement
    expect(hint.parentElement!.classList.contains('topbar')).toBe(true)
    // .panel is absolutely positioned; the hint must not be one.
    expect(hint.classList.contains('panel')).toBe(false)
  })
})

describe('mobile sheets (#30)', () => {
  it('are disclosures: expanded state, focus moves in, Escape closes and returns focus', () => {
    const { app, el } = setup()
    const btns = [...app.querySelectorAll<HTMLButtonElement>('.sheetbar button')]
    expect(btns.length).toBe(4)
    for (const b of btns) {
      expect(b.hasAttribute('aria-pressed')).toBe(false)
      expect(b.getAttribute('aria-expanded')).toBe('false')
      expect(document.getElementById(b.getAttribute('aria-controls') ?? '')).not.toBeNull()
    }
    const feedBtn = btns.find(b => b.textContent === 'Feed')!
    feedBtn.focus()
    feedBtn.click()
    const feed = document.getElementById(feedBtn.getAttribute('aria-controls')!)!
    expect(el.dataset.sheet).toBe('feed')
    expect(feedBtn.getAttribute('aria-expanded')).toBe('true')
    expect(feed.contains(document.activeElement)).toBe(true)
    document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(el.dataset.sheet).toBe('none')
    expect(feedBtn.getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(feedBtn)
    // Escape with no sheet open does nothing.
    feedBtn.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(document.activeElement).toBe(feedBtn)
  })
})

describe('mobile sheet bar (#31)', () => {
  it('sits on top of the open sheet, whatever its height', () => {
    const observers: (() => void)[] = []
    vi.stubGlobal('ResizeObserver', class { constructor(cb: () => void) { observers.push(cb) } observe() {} disconnect() {} })
    const { app, el } = setup()
    const feed = app.querySelector<HTMLElement>('#hud-feed')!
    let height = 120
    Object.defineProperty(feed, 'offsetHeight', { configurable: true, get: () => height })
    const feedBtn = [...app.querySelectorAll<HTMLButtonElement>('.sheetbar button')].find(b => b.textContent === 'Feed')!
    feedBtn.click()
    expect(el.style.getPropertyValue('--sheet-h')).toBe('120px')
    // collapsing the sheet with its own button shrinks it
    height = 40
    observers.forEach(cb => { cb() })
    expect(el.style.getPropertyValue('--sheet-h')).toBe('40px')
    feedBtn.click()
    expect(el.style.getPropertyValue('--sheet-h')).toBe('')
  })
})

describe('theme button and shortcuts (#56)', () => {
  const mount = () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
    const app = document.createElement('div')
    document.body.append(app)
    const cb = { lens: () => 'ring' as const, onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() }
    mountHud(app, new Store(), cb)
    return { app, cb }
  }
  const press = (key: string, target: EventTarget = document.body) =>
    target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
  afterEach(() => { delete document.documentElement.dataset.theme })

  it('exposes Settings and Terminal buttons in the topbar', () => {
    const { app, cb } = mount()
    const settingsBtn = app.querySelector<HTMLButtonElement>('.settings-btn')!
    const termBtn = app.querySelector<HTMLButtonElement>('.term-btn')!
    expect(settingsBtn.textContent).toContain('Settings')
    expect(termBtn.textContent).toBe('>_')
    settingsBtn.click()
    termBtn.click()
    expect(cb).toBeDefined()
  })
  it('switches views, opens About, cycles the theme and focuses search from the keyboard', () => {
    const { app, cb } = mount()
    press('g')
    expect(cb.onLens).toHaveBeenLastCalledWith('graph')
    press('s')
    expect(cb.onLens).toHaveBeenLastCalledWith('stats')
    press('r')
    expect(cb.onLens).toHaveBeenLastCalledWith('ring')
    press('?')
    expect(cb.onAbout).toHaveBeenCalledTimes(1)
    expect(document.documentElement.dataset.theme).toBeUndefined()
    press('t')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(press('/')).toBe(false) // default prevented: no "/" typed
    expect(document.activeElement).toBe(app.querySelector('input[type="search"]'))
  })
  it('ignores shortcuts while typing, with modifiers, or with a dialog open', () => {
    const { app, cb } = mount()
    const input = app.querySelector<HTMLInputElement>('input[type="search"]')!
    input.focus()
    press('g', input)
    press('?', input)
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'g', ctrlKey: true, bubbles: true }))
    const dlg = document.createElement('dialog')
    dlg.setAttribute('open', '')
    document.body.append(dlg)
    press('s', dlg)
    expect(cb.onLens).not.toHaveBeenCalled()
    expect(cb.onAbout).not.toHaveBeenCalled()
  })
})

// jsdom may lack PointerEvent, so the pointer type is set by hand.
const pointer = (type: string, pointerType = 'mouse') => Object.assign(new Event(type), { pointerType })

describe('feed pause (#57)', () => {
  const kpi = { nodesAlive: 1, nodesSeen48h: 2, torrentsInWindow: 3, bytesIndexed: 4, queriesPerSec: 5, responseRate: 0.5, funnel: { discovered: 1, fetched: 1, failed: 0 } }
  const item = (c: string) => ({ infohash: c.repeat(40), name: 'n' + c, size: 1, files: 1, category: 'video', seeders: 0, leechers: 0, at: 1 })
  const frame = (type: 'state' | 'delta', feed: ReturnType<typeof item>[]) => ({
    type, at: 1, kpi, spark: { queries: [], discovered: [], responseRate: [] },
    ring: { slices: [], chords: [], ticks: [] }, graph: { nodes: [], edges: [] }, feed,
  }) as any
  const mount = () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
    const app = document.createElement('div')
    document.body.append(app)
    const store = new Store()
    mountHud(app, store, { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() })
    store.apply(frame('state', [item('a')]), 0)
    vi.advanceTimersByTime(300)
    const list = app.querySelector('#hud-feed ol') as HTMLOListElement
    const names = () => [...list.querySelectorAll('.name')].map(n => n.textContent)
    const pill = app.querySelector('#hud-feed .feed-pill') as HTMLButtonElement
    const arrive = (c: string) => { store.apply(frame('delta', [item(c)]), 0); vi.advanceTimersByTime(300) }
    return { app, list, names, pill, arrive, store }
  }
  afterEach(() => vi.useRealTimers())

  it('holds new rows while the pointer is over the feed, and says how many wait', () => {
    const { app, names, pill, arrive } = mount()
    const panel = app.querySelector('#hud-feed')!
    expect(names()).toEqual(['na'])
    expect(pill.hidden).toBe(true)
    panel.dispatchEvent(pointer('pointerenter'))
    arrive('b')
    arrive('c')
    expect(names()).toEqual(['na'])
    expect(pill.hidden).toBe(false)
    expect(pill.textContent).toBe('2 new ↑')
    panel.dispatchEvent(pointer('pointerleave'))
    vi.advanceTimersByTime(300)
    expect(names()).toEqual(['nc', 'nb', 'na'])
    expect(pill.hidden).toBe(true)
  })
  it('a touch pointer does not hold the feed still', () => {
    const { app, names, pill, arrive } = mount()
    const panel = app.querySelector('#hud-feed')!
    panel.dispatchEvent(pointer('pointerenter', 'touch'))
    arrive('b')
    expect(names()).toEqual(['nb', 'na'])
    expect(pill.hidden).toBe(true)
    panel.dispatchEvent(pointer('pointerleave', 'touch'))
  })
  it('holds rows while one has keyboard focus', () => {
    const { list, names, arrive } = mount()
    ;(list.querySelector('li button') as HTMLElement).focus()
    arrive('b')
    expect(names()).toEqual(['na'])
    ;(list.querySelector('li button') as HTMLElement).blur()
    vi.advanceTimersByTime(300)
    expect(names()).toEqual(['nb', 'na'])
  })
  it('shows the waiting rows when the pill is clicked', () => {
    const { app, names, pill, arrive } = mount()
    app.querySelector('#hud-feed')!.dispatchEvent(pointer('pointerenter'))
    arrive('b')
    pill.click()
    expect(names()).toEqual(['nb', 'na'])
    expect(pill.hidden).toBe(true)
    arrive('c')
    expect(names()).toEqual(['nb', 'na']) // still hovered: held again
  })
  it('applies masks and blocks to existing rows even while paused', () => {
    const { app, list, names, store } = mount()
    const row = list.querySelector('li')!
    ;(app.querySelector('#hud-feed .feed-pause') as HTMLButtonElement).click()
    const masked = { ...item('a'), name: 'Adult content', masked: true }
    store.apply({ ...frame('delta', [masked]), feedRevision: 1 }, 0)
    vi.advanceTimersByTime(300)
    expect(names()).toEqual(['Adult content'])
    expect(list.querySelector('li')).toBe(row)
    expect(row.classList.contains('masked')).toBe(true)
    expect(row.querySelector('button')!.getAttribute('title')).toBe('Title hidden (adult content)')
    store.apply({ ...frame('delta', []), feedRevision: 2 }, 0)
    vi.advanceTimersByTime(300)
    expect(names()).toEqual([])
  })
  it('pauses and resumes with the button and the p key', () => {
    const { app, names, arrive } = mount()
    const btn = app.querySelector('#hud-feed .feed-pause') as HTMLButtonElement
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    btn.click()
    expect(btn.getAttribute('aria-pressed')).toBe('true')
    arrive('b')
    expect(names()).toEqual(['na'])
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'p', bubbles: true, cancelable: true }))
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    vi.advanceTimersByTime(300)
    expect(names()).toEqual(['nb', 'na'])
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'p', bubbles: true, cancelable: true }))
    expect(btn.getAttribute('aria-pressed')).toBe('true')
  })
})

describe('HUD placeholders and connection status', () => {
  const kpi = { nodesAlive: 12, nodesSeen48h: 2, torrentsInWindow: 3, bytesIndexed: 4, queriesPerSec: 5, responseRate: 0.5, funnel: { discovered: 9, fetched: 1, failed: 0 } }
  const state = () => ({
    type: 'state', at: 1, kpi, spark: { queries: [{ t: 1, v: 5 }], discovered: [], responseRate: [] },
    ring: { slices: [], chords: [], ticks: [] }, graph: { nodes: [], edges: [] }, feed: [],
  }) as any
  const mount = (onRetry = vi.fn()) => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
    const app = document.createElement('div')
    document.body.append(app)
    const store = new Store()
    mountHud(app, store, { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn(), onRetry })
    return { app, store, onRetry }
  }
  afterEach(() => vi.useRealTimers())

  it('shows dashes, not zeros, until the first frame', () => {
    const { app, store } = mount()
    const nums = () => [...app.querySelectorAll('.kpi b')].map(b => b.textContent)
    expect(nums()).toEqual(['—', '—', '—', '—'])
    expect(app.querySelector('.funnel')!.textContent).toContain('waiting for the first frame')
    expect([...app.querySelectorAll('.spark .num')].map(n => n.textContent)).toEqual(['—', '—', '—'])
    store.apply(state(), 0)
    vi.advanceTimersByTime(300)
    expect(nums()[0]).toBe('12')
    expect(app.querySelector('.funnel')!.textContent).toContain('fetch success')
  })

  it('tells a busy server from a lost connection', () => {
    const { app, store } = mount()
    const status = app.querySelector('.status') as HTMLElement
    store.setStatus('busy')
    vi.advanceTimersByTime(300)
    expect(status.textContent).toBe('busy, polling')
    store.setStatus('polling')
    vi.advanceTimersByTime(300)
    expect(status.textContent).toContain('connection lost')
  })

  it('offline shows the last update time and a Retry now button that calls onRetry', () => {
    const { app, store, onRetry } = mount()
    const retry = app.querySelector('.retry-now') as HTMLButtonElement
    expect(retry.hidden).toBe(true)
    store.apply(state(), new Date(2026, 10, 24, 9, 5, 7).getTime())
    store.setStatus('offline')
    vi.advanceTimersByTime(300)
    expect((app.querySelector('.status') as HTMLElement).textContent).toBe('offline · last update 09:05:07')
    expect(retry.hidden).toBe(false)
    retry.click()
    expect(onRetry).toHaveBeenCalledTimes(1)
    store.setStatus('live')
    vi.advanceTimersByTime(300)
    expect(retry.hidden).toBe(true)
  })

  it('says "no data yet" when offline before any frame', () => {
    const { app, store } = mount()
    store.setStatus('offline')
    vi.advanceTimersByTime(300)
    expect((app.querySelector('.status') as HTMLElement).textContent).toBe('offline · no data yet')
  })
})

describe('search box', () => {
  it('has a clear button that shows only with text, and Escape clears before leaving', () => {
    const { app } = setup()
    const input = app.querySelector('.topbar input') as HTMLInputElement
    const clear = app.querySelector('.search-clear') as HTMLButtonElement
    expect(clear.hidden).toBe(true)
    input.value = 'ubuntu'
    input.dispatchEvent(new Event('input'))
    expect(clear.hidden).toBe(false)
    input.focus()
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(input.value).toBe('')
    expect(clear.hidden).toBe(true)
    expect(document.activeElement).toBe(input)
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(document.activeElement).not.toBe(input)
    input.value = 'x'
    input.dispatchEvent(new Event('input'))
    clear.click()
    expect(input.value).toBe('')
  })
})
