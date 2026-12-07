// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest'
import { Store } from '../store'
import { mountRing } from './ring'

describe('mountRing', () => {
  it('renders a frame and cleans up', () => {
    const calls: string[] = []
    const ctx = new Proxy({}, { get: (_t, p) => (p === 'canvas' ? undefined : () => { calls.push(String(p)); return undefined }), set: () => true })
    HTMLCanvasElement.prototype.getContext = vi.fn(() => ctx) as any
    ;(globalThis as any).ResizeObserver = class { observe() {} disconnect() {} }
    ;(globalThis as any).matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
    const root = document.createElement('div')
    document.body.append(root)
    const store = new Store()
    store.fx.chords.push({ a: 0, b: 180, born: Date.now() })
    store.fx.ticks.push({ s: 90, born: Date.now() })
    let cb: FrameRequestCallback | null = null
    const lens = mountRing(root, store, { raf: f => { cb = f; return 1 }, caf: () => {} })
    expect(root.querySelector('canvas')).not.toBeNull()
    cb!(performance.now())
    expect(calls).toContain('fill')
    expect(calls).toContain('quadraticCurveTo')
    lens.destroy()
    expect(root.querySelector('canvas')).toBeNull()
  })
  it('with reduced motion, still shows lookups and discoveries, drawn still (#64)', () => {
    let log: string[] = []
    const ctx = new Proxy({}, {
      get: (_t, p) => (p === 'canvas' ? undefined : (...a: unknown[]) => { log.push(`${String(p)}(${a.map(x => typeof x === 'number' ? x.toFixed(1) : x).join(',')})`); return undefined }),
      set: (_t, p, v) => { log.push(`${String(p)}=${v}`); return true },
    })
    HTMLCanvasElement.prototype.getContext = vi.fn(() => ctx) as any
    ;(globalThis as any).ResizeObserver = class { observe() {} disconnect() {} }
    ;(globalThis as any).matchMedia = (q: string) => ({ matches: q.includes('reduce'), addEventListener() {}, removeEventListener() {} })
    vi.useFakeTimers({ toFake: ['Date', 'performance'] })
    try {
      const root = document.createElement('div')
      document.body.append(root)
      const store = new Store()
      store.fx.chords.push({ a: 0, b: 180, born: Date.now() - 500 })
      store.fx.ticks.push({ s: 90, born: Date.now() - 500 })
      let cb: FrameRequestCallback | null = null
      const lens = mountRing(root, store, { raf: f => { cb = f; return 1 }, caf: () => {} })
      cb!(performance.now())
      expect(log.some(c => c.startsWith('quadraticCurveTo'))).toBe(true) // lookups
      const fx = (l: string[]) => l.slice(l.findIndex(c => c.startsWith('globalAlpha')))
      const first = fx(log)
      expect(first.filter(c => c.startsWith('lineTo')).length).toBeGreaterThan(0) // discoveries
      // A second later the frame is the same: nothing fades or moves.
      vi.advanceTimersByTime(1000)
      log = []
      cb!(performance.now())
      expect(fx(log)).toEqual(first)
      lens.destroy()
    } finally { vi.useRealTimers() }
  })

  const fakeCtx = () => new Proxy({}, { get: (_t, p) => (p === 'canvas' ? undefined : () => undefined), set: () => true })
  const stubEnv = (media: (q: string) => unknown = () => ({ matches: false, addEventListener() {}, removeEventListener() {} })) => {
    ;(globalThis as any).ResizeObserver = class { observe() {} disconnect() {} }
    ;(globalThis as any).matchMedia = media
  }

  it('shows a message instead of throwing when there is no 2D context', () => {
    HTMLCanvasElement.prototype.getContext = vi.fn(() => null) as any
    stubEnv()
    const root = document.createElement('div')
    const lens = mountRing(root, new Store(), { raf: () => 1, caf: () => {} })
    expect(root.textContent).toContain('needs a 2D canvas')
    expect(root.querySelector('canvas')).toBeNull()
    lens.destroy()
    expect(root.childElementCount).toBe(0)
  })

  it('keeps drawing after a frame throws, and reports nothing without installation', () => {
    let boom = true
    const ctx = new Proxy({}, { get: (_t, p) => (p === 'canvas' ? undefined : () => { if (boom && p === 'clearRect') throw new Error('lost context'); return undefined }), set: () => true })
    HTMLCanvasElement.prototype.getContext = vi.fn(() => ctx) as any
    stubEnv()
    const root = document.createElement('div')
    let cb: FrameRequestCallback | null = null
    let armed = 0
    const lens = mountRing(root, new Store(), { raf: f => { cb = f; armed++; return armed }, caf: () => {} })
    const before = armed
    expect(() => cb!(performance.now())).not.toThrow()
    expect(armed).toBe(before + 1) // re-armed despite the throw
    boom = false
    expect(() => cb!(performance.now())).not.toThrow()
    lens.destroy()
  })

  it('stops the loop while the tab is hidden and resumes when visible', () => {
    HTMLCanvasElement.prototype.getContext = vi.fn(() => fakeCtx()) as any
    stubEnv()
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    const root = document.createElement('div')
    let cb: FrameRequestCallback | null = null
    let armed = 0
    const lens = mountRing(root, new Store(), { raf: f => { cb = f; armed++; return armed }, caf: () => {} })
    hidden.mockReturnValue(true)
    const n = armed
    cb!(performance.now())
    expect(armed).toBe(n) // not re-armed while hidden
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(armed).toBe(n + 1)
    lens.destroy()
    hidden.mockRestore()
  })

  it('follows a live change of prefers-reduced-motion', () => {
    HTMLCanvasElement.prototype.getContext = vi.fn(() => fakeCtx()) as any
    let listener: ((e: { matches: boolean }) => void) | undefined
    let removed = false
    stubEnv(() => ({ matches: false, addEventListener: (_t: string, l: any) => { listener = l }, removeEventListener: () => { removed = true } }))
    const root = document.createElement('div')
    const lens = mountRing(root, new Store(), { raf: () => 1, caf: () => {} })
    expect(listener).toBeDefined()
    listener!({ matches: true }) // must not throw; the next frame draws still
    lens.destroy()
    expect(removed).toBe(true)
  })

  it('can be walked with the arrow keys, announcing each slice', () => {
    HTMLCanvasElement.prototype.getContext = vi.fn(() => fakeCtx()) as any
    stubEnv()
    const root = document.createElement('div')
    document.body.append(root)
    const lens = mountRing(root, new Store(), { raf: () => 1, caf: () => {} })
    const canvas = root.querySelector('canvas') as HTMLCanvasElement
    const live = root.querySelector('[aria-live]') as HTMLElement
    expect(canvas.tabIndex).toBe(0)
    const key = (k: string) => canvas.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))
    key('ArrowRight')
    expect(live.textContent).toBe('0x0000…–0x00b6…  ·  no activity')
    key('ArrowRight')
    expect(live.textContent).toContain('0x00b7…')
    key('ArrowLeft'); key('ArrowLeft')
    expect(live.textContent).toContain('0xff4a…') // wrapped to the last slice
    key('Home')
    expect(live.textContent).toContain('0x0000…')
    const tip = root.querySelector('.ring-tip') as HTMLElement
    expect(tip.hidden).toBe(false)
    expect(tip.textContent).toBe(live.textContent)
    key('Escape')
    expect(tip.hidden).toBe(true)
    lens.destroy()
    root.remove()
  })
})
