import { describe, expect, it } from 'vitest'
import { barRows, columnWidth, countryValues, orderedBuckets, restartTimes, seriesRows, shortLabel, sumSeries, breakGaps } from './shape'

describe('shape', () => {
  it('seriesRows flattens and labels', () => {
    const rows = seriesRows([{ metric: 'responses', points: [{ t: 60, v: 2 }] }, { metric: 'timeouts', points: [{ t: 60, v: 1 }] }], { responses: 'answered' })
    expect(rows).toEqual([{ t: new Date(60_000), v: 2, s: 'answered' }, { t: new Date(60_000), v: 1, s: 'timeouts' }])
  })
  it('countryValues maps alpha-2 to ISO numeric and drops unknowns', () => {
    const m = countryValues([{ key: 'DE', count: 5 }, { key: 'US', count: 3 }, { key: '??', count: 9 }, { key: 'other', count: 1 }])
    expect(m.get('276')).toBe(5)
    expect(m.get('840')).toBe(3)
    expect(m.size).toBe(2)
  })
  it('countryValues keys match world-atlas ids, which are zero-padded', () => {
    expect(countryValues([{ key: 'AF', count: 4 }]).get('004')).toBe(4)
  })
  it('orderedBuckets keeps server order', () => {
    expect(orderedBuckets([{ key: '<10MB', count: 1 }, { key: '>16GB', count: 2 }]).map(b => b.key)).toEqual(['<10MB', '>16GB'])
  })
  it('barRows keeps buckets that share a label apart', () => {
    const r = barRows([{ key: '64500', label: 'Same Org', count: 5 }, { key: '64501', label: 'Same Org', count: 3 }, { key: '64502', count: 1 }], 10)
    expect(r.map(x => x.id)).toEqual(['0', '1', '2'])
    expect(r.map(x => x.label)).toEqual(['Same Org', 'Same Org', '64502'])
  })
  it('columnWidth matches the auto-fill grid', () => {
    expect(columnWidth(358)).toBe(358) // phone: one full-width column
    expect(columnWidth(800)).toBe(800) // two 420 px columns do not fit
    expect(columnWidth(900)).toBe(438) // two columns
    expect(columnWidth(1328)).toBe(426) // stats view grid at 1440 px: three columns
  })
})

describe('shortLabel', () => {
  it('keeps short labels and ellipsizes long ones to fit the axis', () => {
    expect(shortLabel('Russia')).toBe('Russia')
    expect(shortLabel('LeaseWeb Netherlands B.V.')).toBe('LeaseWeb Netherlands…') // trailing space trimmed
    expect(shortLabel('UNICOM China169 Backbone Network').length).toBeLessThanOrEqual(22)
    expect(shortLabel('UNICOM China169 Backbone Network').endsWith('…')).toBe(true)
  })
})

describe('restartTimes', () => {
  // uptime_s per minute: started at 1000, restarted at ~1600 and at ~3020.
  const uptime = { metric: 'uptime_s', points: [
    { t: 1080, v: 80 }, { t: 1140, v: 140 }, { t: 1200, v: 200 }, { t: 1560, v: 560 },
    { t: 1680, v: 75 }, { t: 1740, v: 135 }, { t: 3000, v: 1395 },
    { t: 3060, v: 41 }, { t: 3120, v: 101 },
  ] }
  it('finds each restart from drops in uptime, ignoring the first start', () => {
    expect(restartTimes(uptime)).toEqual([new Date(1605_000), new Date(3019_000)])
  })
  it('returns nothing without data or restarts', () => {
    expect(restartTimes(undefined)).toEqual([])
    expect(restartTimes({ metric: 'uptime_s', points: [{ t: 60, v: 60 }, { t: 120, v: 120 }] })).toEqual([])
  })
})

describe('sumSeries (#22)', () => {
  it('adds series point by point into one named series', () => {
    const a = { metric: 'x.a', points: [{ t: 1, v: 1 }, { t: 2, v: 2 }] }
    const b = { metric: 'x.b', points: [{ t: 2, v: 5 }, { t: 3, v: 1 }] }
    expect(sumSeries([a, b], 'x')).toEqual({ metric: 'x', points: [{ t: 1, v: 1 }, { t: 2, v: 7 }, { t: 3, v: 1 }] })
    expect(sumSeries([], 'x')).toEqual({ metric: 'x', points: [] })
  })
})

describe('breakGaps (#23)', () => {
  const at = (m: number, s = 'a') => ({ t: new Date(m * 60_000), v: m, s })
  it('inserts one NaN point inside each gap longer than twice the sampling interval', () => {
    const out = breakGaps([at(0), at(1), at(2), at(10), at(11), at(0, 'b'), at(1, 'b')])
    expect(out.filter(r => Number.isNaN(r.v)).map(r => [r.s, +r.t / 60_000])).toEqual([['a', 6]])
    expect(out.length).toBe(8)
  })
  it('leaves regular series alone', () => {
    const rs = [at(0), at(1), at(2), at(3)]
    expect(breakGaps(rs)).toEqual(rs)
  })
})
