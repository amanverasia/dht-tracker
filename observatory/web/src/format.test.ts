import { describe, expect, it } from 'vitest'
import { ago, bytes, count, formatTimestamp, magnet, pct, sliceRange, plural } from './format'

describe('format', () => {
  it('bytes', () => {
    expect(bytes(0)).toBe('0 B')
    expect(bytes(999)).toBe('999 B')
    expect(bytes(4_343_200_000_000)).toBe('4.3 TB')
    expect(bytes(5_800_000_000)).toBe('5.8 GB')
  })
  it('count', () => {
    expect(count(950)).toBe('950')
    expect(count(1234)).toBe('1.2k')
    expect(count(1_284_551)).toBe('1.3M')
  })
  it('pct', () => {
    expect(pct(0.664)).toBe('66%')
    expect(pct(0)).toBe('0%')
  })
  it('ago', () => {
    const now = 1_800_000_000_000
    expect(ago(1_800_000_000 - 3, now)).toBe('3s ago')
    expect(ago(1_800_000_000 - 300, now)).toBe('5m ago')
    expect(ago(1_800_000_000 - 7200, now)).toBe('2h ago')
    expect(ago(1_800_000_000 + 5, now)).toBe('just now')
  })
  it('magnet', () => {
    const ih = 'a'.repeat(40)
    expect(magnet(ih, 'Ubuntu 26.04', false)).toBe(`magnet:?xt=urn:btih:${ih}&dn=Ubuntu%2026.04`)
    expect(magnet(ih, 'Adult content', true)).toBe(`magnet:?xt=urn:btih:${ih}`)
  })
  it('sliceRange matches Go agg.Slice', () => {
    expect(sliceRange(0)).toEqual(['0000', '00b6'])
    expect(sliceRange(180)).toEqual(['8000', '80b6'])
    expect(sliceRange(359)).toEqual(['ff4a', 'ffff'])
  })
})

describe('plural (#58)', () => {
  it('uses the singular only for exactly one', () => {
    expect(plural(1, 'file')).toBe('1 file')
    expect(plural(0, 'file')).toBe('0 files')
    expect(plural(2, 'seeder')).toBe('2 seeders')
    expect(plural(1500, 'file')).toBe('1.5k files')
  })
})

describe('unit boundaries (#47)', () => {
  it('count picks the unit after rounding', () => {
    expect(count(999.6)).toBe('1.0k')
    expect(count(999_949)).toBe('999.9k')
    expect(count(999_960)).toBe('1.0M')
    expect(count(999_960_000)).toBe('1.0B')
    expect(count(1e9)).toBe('1.0B')
    expect(count(2.5e12)).toBe('2.5T')
  })
  it('bytes picks the unit after rounding', () => {
    expect(bytes(999.6)).toBe('1.0 kB')
    expect(bytes(999_949)).toBe('999.9 kB')
    expect(bytes(999_960)).toBe('1.0 MB')
    expect(bytes(999_960_000_000)).toBe('1.0 TB')
    expect(bytes(1e18)).toBe('1000.0 PB')
  })
})

describe('swarmUnknown', () => {
  it('is true only when scraped is explicitly false', async () => {
    const { swarmUnknown } = await import('./format')
    expect(swarmUnknown({ scraped: false })).toBe(true)
    expect(swarmUnknown({ scraped: true })).toBe(false)
    expect(swarmUnknown({})).toBe(false)
  })
})

describe('formatTimestamp', () => {
  it('supports utc, datetime, unix, and swatch .beats formats', () => {
    const ts = Date.UTC(2026, 10, 26, 11, 0, 0) / 1000 // 12:00 BMT = @500.00
    expect(formatTimestamp(ts, 'unix')).toBe(String(ts))
    expect(formatTimestamp(ts, 'utc')).toBe('11:00 UTC')
    expect(formatTimestamp(ts, 'swatch')).toBe('@500.00')
    expect(formatTimestamp(ts, 'datetime')).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/)
  })
})
