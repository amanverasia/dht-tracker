import { describe, expect, it } from 'vitest'
import { describeKey as say, neighbourhood, parseKey, sliceOf, xorBands } from './keyspace'
import { circDist, HOP_MS, hopsShown, replayDone, summary } from './replay'

const ih = '0123456789abcdef0123456789abcdef01234567'

describe('parseKey', () => {
  it('accepts hex, urn:btih, magnet links and base32', () => {
    expect(parseKey(ih)).toBe(ih)
    expect(parseKey(`  ${ih.toUpperCase()}\n`)).toBe(ih)
    expect(parseKey(`urn:btih:${ih}`)).toBe(ih)
    expect(parseKey(`magnet:?xt=urn:btih:${ih}&dn=Some%20Name&tr=udp%3A%2F%2Fx`)).toBe(ih)
    expect(parseKey(`MAGNET:?dn=x&xt=urn:btih:${ih}`)).toBe(ih)
    // 20 bytes of 0x00 then 0x01, in base32: "AAAA…" (32 chars) decodes to 20 bytes.
    expect(parseKey('A'.repeat(32))).toBe('0'.repeat(40))
    expect(parseKey('7'.repeat(32))).toBe('f'.repeat(40))
  })
  it('rejects everything else', () => {
    for (const bad of ['', 'ubuntu', ih.slice(1), `${ih}0`, 'magnet:?dn=x', `magnet:?xt=urn:ed2k:${ih}`, 'zz'.repeat(20), '1'.repeat(32).replace('1', '0')]) {
      expect(parseKey(bad)).toBeUndefined()
    }
  })
})

describe('sliceOf', () => {
  it('matches the server mapping of the top 16 bits to 360 slices', () => {
    expect(sliceOf('0000'.padEnd(40, '0'))).toBe(0)
    expect(sliceOf('ffff'.padEnd(40, 'f'))).toBe(359)
    expect(sliceOf('8000'.padEnd(40, '0'))).toBe(180)
    expect(sliceOf('4000'.padEnd(40, '0'))).toBe(90)
  })
})

describe('neighbourhood', () => {
  it('counts a slice and its neighbours, wrapping round the ring', () => {
    const nodes = new Array<number>(360).fill(0)
    nodes[0] = 5; nodes[1] = 2; nodes[359] = 3; nodes[358] = 1; nodes[100] = 9
    const n = neighbourhood(nodes, 0, 2)
    expect(n).toMatchObject({ slice: 0, here: 5, near: 11, total: 20, from: 358, to: 2 })
    expect(neighbourhood(nodes, 100, 1).near).toBe(9)
    expect(neighbourhood([], 3).total).toBe(0)
  })
  it('describes the result in words', () => {
    const nodes = new Array<number>(360).fill(1)
    expect(say(neighbourhood(nodes, 10), ih)).toContain('1 alive node sits in that slice and 5 within 2 slices')
  })
  it('computes 4 nested XOR prefix bands for an infohash', () => {
    const bands = xorBands('8000'.padEnd(40, '0'))
    expect(bands).toHaveLength(4)
    expect(bands[0]).toEqual({ bits: 1, from: 180, to: 360 })
    expect(bands[1]).toEqual({ bits: 2, from: 180, to: 270 })
    expect(bands[2]).toEqual({ bits: 3, from: 180, to: 225 })
  })
})

describe('replay', () => {
  const trace = { at: 1, target: 100, hops: [{ slice: 10, ok: true }, { slice: 90, ok: false }, { slice: 99, ok: true }] }
  it('measures distance round the ring', () => {
    expect(circDist(358, 2)).toBe(4)
    expect(circDist(0, 180)).toBe(180)
    expect(circDist(5, 5)).toBe(0)
  })
  it('reveals one hop per step, or all at once when still', () => {
    expect(hopsShown(trace, 0, false)).toBe(1)
    expect(hopsShown(trace, HOP_MS * 1.5, false)).toBe(2)
    expect(hopsShown(trace, 1e9, false)).toBe(3)
    expect(hopsShown(trace, 0, true)).toBe(3)
    expect(replayDone(trace, 3 * HOP_MS)).toBe(false)
    expect(replayDone(trace, 3 * HOP_MS + 900)).toBe(true)
  })
  it('summarises a lookup, with the order for screen readers', () => {
    const s = summary(trace)
    expect(s).toContain('asked 3 nodes (2 answered)')
    expect(s).toContain('started 90 slices from the target')
    expect(s).toContain('closest query landed 1 slice away')
    expect(s).toContain('10, 90, 99')
    expect(summary({ at: 1, target: 4, hops: [] })).toContain('no queries recorded')
  })
})
