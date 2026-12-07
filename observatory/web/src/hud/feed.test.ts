// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { FeedItem } from '../types'
import { filterFeed, readCategory, refreshAges, renderFeed, writeCategory } from './feed'

const item = (c: string, category: string, at: number): FeedItem =>
  ({ infohash: c.repeat(40), name: 'n' + c, size: 1, files: 1, category, seeders: 0, leechers: 0, at })

afterEach(() => { vi.unstubAllGlobals(); localStorage.clear() })

describe('refreshAges', () => {
  it('moves ages on without adding, removing or reordering rows', () => {
    const list = document.createElement('ol')
    const t0 = 1_800_000_000
    renderFeed(list, [item('a', 'video', t0 - 3), item('b', 'audio', t0 - 10)], new Set(), () => {})
    const rows = [...list.children]
    const ageOf = (li: Element) => li.querySelector('.meta')!.textContent
    refreshAges(list, (t0 - 3 + 3) * 1000)
    expect(ageOf(rows[0]!)).toContain('3s ago')
    refreshAges(list, (t0 + 120) * 1000)
    expect(ageOf(rows[0]!)).toContain('2m ago')
    expect(ageOf(rows[1]!)).toContain('2m ago')
    expect([...list.children]).toEqual(rows)
  })
  it('ignores a list that was never rendered', () => {
    expect(() => refreshAges(document.createElement('ol'))).not.toThrow()
  })
})

describe('category filter', () => {
  const items = [item('a', 'video', 1), item('b', 'adult', 1), item('c', 'other', 1)]
  it('keeps one category and All restores everything', () => {
    expect(filterFeed(items, 'video').map(i => i.category)).toEqual(['video'])
    expect(filterFeed(items, '')).toHaveLength(3)
  })
  it('renders only the filtered rows and brings the rest back with All', () => {
    const list = document.createElement('ol')
    renderFeed(list, filterFeed(items, 'video'), new Set(), () => {})
    expect(list.children).toHaveLength(1)
    renderFeed(list, filterFeed(items, ''), new Set(), () => {})
    expect(list.children).toHaveLength(3)
  })
  it('remembers the choice, and an unknown stored value means All', () => {
    writeCategory('games')
    expect(readCategory()).toBe('games')
    localStorage.setItem('hud:feed-cat', 'not-a-category')
    expect(readCategory()).toBe('')
  })
  it('survives localStorage throwing', () => {
    vi.stubGlobal('localStorage', {
      getItem() { throw new Error('denied') },
      setItem() { throw new Error('denied') },
    })
    expect(readCategory()).toBe('')
    expect(() => writeCategory('video')).not.toThrow()
  })
})

describe('row semantics', () => {
  it('puts a native button inside each <li>, with no role on the li', () => {
    const list = document.createElement('ol')
    const open = vi.fn()
    renderFeed(list, [item('a', 'video', 1)], new Set(), open)
    const li = list.querySelector('li')!
    expect(li.hasAttribute('role')).toBe(false)
    expect(li.hasAttribute('tabindex')).toBe(false)
    const btn = li.querySelector('button')!
    expect(btn.getAttribute('type')).toBe('button')
    btn.click()
    expect(open).toHaveBeenCalledWith('a'.repeat(40))
  })
  it('watch filter excludes masked and adult rows cleanly', () => {
    const plain: FeedItem = { infohash: 'a'.repeat(40), name: 'Ubuntu Release', size: 1, files: 1, category: 'software', seeders: 0, leechers: 0, at: 1 }
    const masked: FeedItem = { infohash: 'b'.repeat(40), name: 'Ubuntu Secret', size: 1, files: 1, category: 'software', seeders: 0, leechers: 0, at: 1, masked: true }
    const adult: FeedItem = { infohash: 'c'.repeat(40), name: 'Ubuntu Adult', size: 1, files: 1, category: 'adult', seeders: 0, leechers: 0, at: 1 }
    const out = filterFeed([plain, masked, adult], '', 'ubuntu')
    expect(out.map(x => x.infohash)).toEqual(['a'.repeat(40)])
  })
})
