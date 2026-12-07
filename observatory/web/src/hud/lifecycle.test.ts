// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { duration } from '../format'
import type { Torrent } from '../types'
import { lifecycle } from './detail'

const NOW = 1_800_000_000_000
const t = (over: Partial<Torrent>): Torrent => ({ infohash: 'a'.repeat(40), name: 'x', size: 1, files: 1, category: 'video', seeders: 3, leechers: 1, scraped: true, firstSeen: NOW / 1000 - 3600 * 5, lastSeen: NOW / 1000 - 60, ...over })

describe('duration', () => {
  it('writes the two largest units', () => {
    expect([0, 45, 720, 3600, 12_000, 90_000, 172_800].map(duration)).toEqual(['0s', '45s', '12m', '1h', '3h 20m', '1d 1h', '2d'])
  })
})

describe('lifecycle', () => {
  it('draws the first-to-last-seen span on the 48-hour window, with how long it was active', () => {
    const el = lifecycle(t({}), NOW)
    const span = el.querySelector<HTMLElement>('.life-span')!
    // First seen 5 h ago on a 48 h scale: starts at ~89.6%; it ran 4 h 59 m.
    expect(parseFloat(span.style.left)).toBeCloseTo(89.58, 1)
    expect(parseFloat(span.style.width)).toBeCloseTo(10.35, 1)
    expect(el.querySelector('[role=img]')!.getAttribute('aria-label')).toBe('First seen 5h ago, last seen 1m ago: active for 4h 59m.')
    expect(el.textContent).toContain('swarm 3 seeders / 1 leecher')
    expect(el.querySelector('a.help[href="#learn/lifecycle"]')).not.toBeNull()
  })
  it('keeps a tiny span visible, and says when the swarm is unknown or the torrent just appeared', () => {
    const just = lifecycle(t({ firstSeen: NOW / 1000 - 10, lastSeen: NOW / 1000 - 10, scraped: false }), NOW)
    expect(parseFloat(just.querySelector<HTMLElement>('.life-span')!.style.width)).toBeGreaterThanOrEqual(1.5)
    expect(just.textContent).toContain('under a minute')
    expect(just.textContent).toContain('swarm size unknown')
  })
  it('clamps a torrent first seen before the window to its left edge', () => {
    const el = lifecycle(t({ firstSeen: NOW / 1000 - 3 * 86400 }), NOW)
    expect(parseFloat(el.querySelector<HTMLElement>('.life-span')!.style.left)).toBe(0)
  })
})
