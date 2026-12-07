import { describe, expect, it } from 'vitest'
import type { Bucket, CategoryHour, HistoryPoint } from '../types'
import { categoryRows, clientShareRows, dayNight, risingWords, snapshotIndex, squarify } from './insight'

const b = (key: string, count: number): Bucket => ({ key, count })

describe('snapshotIndex', () => {
  const times = [100, 200, 300, 400]
  it('picks the newest snapshot at or before the time', () => {
    expect(snapshotIndex(times, 250)).toBe(1)
    expect(snapshotIndex(times, 300)).toBe(2)
    expect(snapshotIndex(times, 999)).toBe(3)
  })
  it('falls back to the oldest, the newest, or nothing', () => {
    expect(snapshotIndex(times, 5)).toBe(0)
    expect(snapshotIndex(times, undefined)).toBe(3)
    expect(snapshotIndex([], 5)).toBe(-1)
  })
})

describe('risingWords', () => {
  it('ranks by growth in share, counting a new word from zero', () => {
    const now = [b('alpha', 50), b('beta', 30), b('gamma', 20)]
    const was = [b('alpha', 50), b('beta', 10), b('delta', 40)]
    const r = risingWords(now, was)
    expect(r.map(x => x.word)).toEqual(['gamma', 'beta'])
    expect(r[0]).toMatchObject({ word: 'gamma', was: 0 })
    expect(r[0]?.delta).toBeCloseTo(0.2)
    expect(r[1]?.was).toBeCloseTo(0.1)
  })
  it('copes with empty lists', () => {
    expect(risingWords(undefined, undefined)).toEqual([])
    expect(risingWords([b('x', 3)], [])[0]?.delta).toBe(1)
  })
})

const pt = (at: number, clients: Bucket[], countries: Bucket[] = []): HistoryPoint => ({ at, clients, countries })

describe('clientShareRows', () => {
  it('turns counts into shares that sum to one, folding the tail into other', () => {
    const pts = [pt(1000, [b('a', 6), b('b', 3), b('c', 1)]), pt(2000, [b('a', 2), b('b', 2), b('other', 6)])]
    const rows = clientShareRows(pts, 2)
    for (const t of [1000, 2000]) {
      const at = rows.filter(r => +r.t === t * 1000)
      expect(at.reduce((s, r) => s + r.v, 0)).toBeCloseTo(1)
      expect(at.map(r => r.s)).toEqual(['a', 'b', 'other'])
    }
    expect(rows.find(r => +r.t === 1000000 && r.s === 'other')?.v).toBeCloseTo(0.1)
  })
  it('skips a snapshot with no clients', () => {
    expect(clientShareRows([pt(1, [])])).toEqual([])
  })
})

describe('dayNight', () => {
  const hourAt = (h: number, day = 0) => Date.UTC(2026, 10, 20 + day, h) / 1000
  it('averages per UTC hour and scales each country to its own peak', () => {
    const pts = [
      pt(hourAt(3), [], [b('DE', 100), b('CN', 10)]),
      pt(hourAt(3, 1), [], [b('DE', 300), b('CN', 30)]),
      pt(hourAt(15), [], [b('DE', 100), b('CN', 80), b('other', 5)]),
    ]
    const d = dayNight(pts, 5)
    expect(d.countries).toEqual(['DE', 'CN'])
    const cell = (c: string, h: number) => d.cells.find(x => x.country === c && x.hour === h)
    expect(cell('DE', 3)?.mean).toBe(200)
    expect(cell('DE', 3)?.rel).toBe(1)
    expect(cell('CN', 15)?.rel).toBe(1)
    expect(cell('CN', 3)?.rel).toBeCloseTo(20 / 80)
    expect(Number.isNaN(cell('DE', 9)?.mean)).toBe(true)
    expect(d.cells).toHaveLength(48)
  })
})

describe('categoryRows', () => {
  it('stacks the eight non-adult categories and drops the hour in progress', () => {
    const hours: CategoryHour[] = [{ t: 0, counts: { video: 4, adult: 9 } }, { t: 3600, counts: { audio: 2 } }]
    const rows = categoryRows(hours, 3600 + 1800)
    expect(rows).toHaveLength(8)
    expect(rows.find(r => r.s === 'video')?.v).toBe(4)
    expect(rows.some(r => r.s === 'adult')).toBe(false)
  })
})

describe('squarify', () => {
  it('fills the rectangle with no overlap', () => {
    const rect = { x: 0, y: 0, w: 400, h: 200 }
    const out = squarify([{ value: 50 }, { value: 30 }, { value: 10 }, { value: 7 }, { value: 3 }], rect)
    expect(out).toHaveLength(5)
    expect(out.reduce((s, r) => s + r.w * r.h, 0)).toBeCloseTo(400 * 200)
    for (const r of out) {
      expect(r.x).toBeGreaterThanOrEqual(-1e-6)
      expect(r.y).toBeGreaterThanOrEqual(-1e-6)
      expect(r.x + r.w).toBeLessThanOrEqual(400 + 1e-6)
      expect(r.y + r.h).toBeLessThanOrEqual(200 + 1e-6)
    }
    for (let i = 0; i < out.length; i++) for (let j = i + 1; j < out.length; j++) {
      const a = out[i]!, c = out[j]!
      const ox = Math.min(a.x + a.w, c.x + c.w) - Math.max(a.x, c.x)
      const oy = Math.min(a.y + a.h, c.y + c.h) - Math.max(a.y, c.y)
      expect(ox > 1e-6 && oy > 1e-6).toBe(false)
    }
    const first = out[0]!
    expect(first.w * first.h).toBeCloseTo((50 / 100) * 400 * 200)
  })
  it('ignores empty items and degenerate boxes', () => {
    expect(squarify([{ value: 0 }], { x: 0, y: 0, w: 10, h: 10 })).toEqual([])
    expect(squarify([{ value: 5 }], { x: 0, y: 0, w: 0, h: 10 })).toEqual([])
    expect(squarify([{ value: 5 }], { x: 3, y: 4, w: 10, h: 10 })[0]).toMatchObject({ x: 3, y: 4, w: 10, h: 10 })
  })
})

describe('bucketDeltas', () => {
  it('computes 24h deltas and flags new buckets', async () => {
    const { bucketDeltas } = await import('./insight')
    const rows = bucketDeltas(
      [
        { key: 'DE', label: 'Germany', count: 150 },
        { key: 'JP', label: 'Japan', count: 80 },
      ],
      [
        { key: 'DE', label: 'Germany', count: 100 },
        { key: 'US', label: 'United States', count: 120 },
      ],
      5,
    )
    expect(rows).toEqual([
      { key: 'DE', label: 'Germany', count: 150, prevCount: 100, pctDelta: 50 },
      { key: 'JP', label: 'Japan', count: 80, prevCount: 0, pctDelta: null },
    ])
    expect(bucketDeltas(undefined, undefined)).toEqual([])
  })
})
