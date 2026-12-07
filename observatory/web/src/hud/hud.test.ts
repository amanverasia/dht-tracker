// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest'
import { rankRows } from '../charts/rank'
import type { FeedItem } from '../types'
import { renderFeed } from './feed'
import { sparkPath } from './spark'
import { must } from '../must'

const evil = '<img src=x onerror="window.__pwned=1">'

describe('hud', () => {
  it('sparkPath', () => {
    expect(sparkPath([1], 100, 20)).toBe('')
    expect(sparkPath([0, 10], 100, 20)).toBe('M0.0,20.0L100.0,0.0')
    expect(sparkPath([5, 5, 5], 100, 20)).toBe('M0.0,10.0L50.0,10.0L100.0,10.0')
  })
  it('rankRows computes shares and keeps order', () => {
    const r = rankRows([{ key: 'DE', label: 'Germany', count: 30 }, { key: 'US', label: 'United States', count: 10 }], 5)
    expect(r).toEqual([{ label: 'Germany', count: 30, share: 0.75 }, { label: 'United States', count: 10, share: 0.25 }])
  })
  it('TestXSS: hostile torrent names render as text', () => {
    const list = document.createElement('ol')
    document.body.append(list)
    const items: FeedItem[] = [{ infohash: 'a'.repeat(40), name: evil, size: 1, files: 1, category: 'video', seeders: 0, leechers: 0, at: 1 }]
    const open = vi.fn()
    renderFeed(list, items, new Set(['a'.repeat(40)]), open)
    expect(list.querySelector('img')).toBeNull()
    expect(list.textContent).toContain('<img src=x')
    expect((window as any).__pwned).toBeUndefined()
    ;(list.querySelector('li > button') as HTMLElement).click()
    expect(open).toHaveBeenCalledWith('a'.repeat(40))
    expect(list.querySelector('li')!.classList.contains('new')).toBe(true)
  })
  it('masked items are styled and keep the mask', () => {
    const list = document.createElement('ol')
    renderFeed(list, [{ infohash: 'b'.repeat(40), name: 'Adult content', size: 1, files: 1, category: 'adult', seeders: 0, leechers: 0, at: 1, masked: true }], new Set(), () => {})
    expect(list.querySelector('li')!.classList.contains('masked')).toBe(true)
  })
  it('reuses rows across updates, so a focused row keeps focus', () => {
    const list = document.createElement('ol')
    document.body.append(list)
    const item = (c: string, at: number): FeedItem => ({ infohash: c.repeat(40), name: 'n' + c, size: 1, files: 1, category: 'video', seeders: 0, leechers: 0, at })
    const now = Math.floor(Date.now() / 1000)
    expect(renderFeed(list, [item('b', now - 5), item('c', now - 9)], new Set(), () => {}).length).toBe(2)
    const focused = list.children[0]!.querySelector('button') as HTMLElement
    focused.focus()
    expect(document.activeElement).toBe(focused)
    // a new torrent arrives, c ages out of the list, and b gets older
    const added = renderFeed(list, [item('a', now), { ...item('b', now - 5), at: now - 3600 }], new Set(['a'.repeat(40)]), () => {})
    expect(added.map(x => x.infohash)).toEqual(['a'.repeat(40)])
    expect([...list.children].map(li => li.querySelector('.name')!.textContent)).toEqual(['na', 'nb'])
    expect(list.children[1]!.querySelector('button')).toBe(focused)
    expect(document.activeElement).toBe(focused)
    expect(focused.querySelector('.meta')!.textContent).toContain('1h')
    expect(must(list.children[0]).classList.contains('new')).toBe(true)
    expect(list.hasAttribute('aria-live')).toBe(false)
    list.remove()
  })
})

describe('hidden tab (#52)', () => {
  it('makes no requests and no DOM updates while hidden, and catches up on return', async () => {
    vi.useFakeTimers()
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    try {
      const { mountHud } = await import('./hud')
      const { Store } = await import('../store')
      const fetchFn = vi.fn(async () => new Response('{}', { status: 200 }))
      vi.stubGlobal('fetch', fetchFn)
      ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
      const app = document.createElement('div')
      document.body.append(app)
      const store = new Store()
      mountHud(app, store, { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() })
      await vi.advanceTimersByTimeAsync(0)
      expect(fetchFn).toHaveBeenCalledTimes(1)
      const status = app.querySelector('.status')!

      hidden.mockReturnValue(true)
      document.dispatchEvent(new Event('visibilitychange'))
      store.setStatus('polling')
      await vi.advanceTimersByTimeAsync(180_000)
      expect(fetchFn).toHaveBeenCalledTimes(1)
      expect(status.textContent).not.toContain('polling')

      hidden.mockReturnValue(false)
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(0)
      expect(fetchFn).toHaveBeenCalledTimes(2)
      expect(status.textContent).toContain('polling')
      expect(app.querySelector('.feed-watch')).not.toBeNull()
      expect(app.querySelector('.palette-btn')).not.toBeNull()
      app.remove()
    } finally {
      hidden.mockRestore()
      vi.useRealTimers()
      vi.unstubAllGlobals()
    }
  })
})
