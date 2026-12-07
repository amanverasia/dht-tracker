import { describe, expect, it } from 'vitest'
import { LABEL_ABOVE, LABEL_BELOW, RING_AMP, SLICES, angleToSlice, ease, heightAt, pointAt, ringBottomReserve, ringGeometry, sliceAngle } from './ring-math'

describe('ring-math', () => {
  it('slice 0 starts at 12 o clock and runs clockwise', () => {
    const [x, y] = pointAt(0, 0, 10, sliceAngle(0))
    expect(Math.abs(x)).toBeLessThan(0.2)
    expect(y).toBeLessThan(-9.9)
    const [x90, y90] = pointAt(0, 0, 10, sliceAngle(90))
    expect(x90).toBeGreaterThan(9.9) // 3 o'clock
    expect(Math.abs(y90)).toBeLessThan(0.2)
  })
  it('angleToSlice inverts sliceAngle', () => {
    for (const s of [0, 1, 89, 180, 270, 359]) expect(angleToSlice(sliceAngle(s))).toBe(s)
    // just counter-clockwise of 12 o'clock (the start of slice 0) wraps to the last slice
    expect(angleToSlice(-Math.PI / 2 - 0.001)).toBe(359)
  })
  it('ease moves toward the target', () => {
    const cur = new Float32Array(SLICES)
    ease(cur, new Array(SLICES).fill(100), 0.5)
    expect(cur[0]).toBe(50)
    ease(cur, new Array(SLICES).fill(100), 0.5)
    expect(cur[0]).toBe(75)
  })
  it('heightAt interpolates and wraps', () => {
    const h = new Float32Array(SLICES)
    h[0] = 0; h[1] = 10; h[359] = 20
    expect(heightAt(h, 0.5)).toBe(5)
    expect(heightAt(h, 359.5)).toBe(10)
  })
})

describe('ringGeometry (#61)', () => {
  // [width, height, top bar's bottom edge] as measured in Chrome, with and
  // without the first-visit hint.
  const cases: [number, number, number][] = [[360, 640, 273], [360, 640, 216], [390, 844, 273], [768, 1024, 197], [1024, 768, 169], [1440, 900, 114], [1280, 720, 114]]
  for (const [W, H, top] of cases) {
    it(`keeps the ring and its 0x00/0x80 labels clear of the top bar and the sheet bar at ${W}x${H}`, () => {
      const g = ringGeometry(W, H, top)
      const reach = g.R * (1 + RING_AMP) // waves at full amplitude
      expect(g.cy - reach - LABEL_ABOVE).toBeGreaterThanOrEqual(top)
      expect(g.cy + reach + LABEL_BELOW).toBeLessThanOrEqual(H - ringBottomReserve(W))
      expect(g.cx + reach).toBeLessThanOrEqual(W)
      expect(g.R).toBeGreaterThan(40)
    })
  }
  it('keeps the old size where there is room', () => {
    expect(ringGeometry(1440, 900, 76).R).toBeCloseTo(270)
  })
})

describe('landscape phones', () => {
  it('shrinks the bottom reserve on a short screen, and the ring grows with it', () => {
    expect(ringBottomReserve(800, 360)).toBeLessThan(ringBottomReserve(800, 600))
    expect(ringBottomReserve(800, 600)).toBe(88)
    expect(ringBottomReserve(800)).toBe(88)
    const tall = ringGeometry(800, 479, 60)
    const wouldBe = (479 - 60 - 88 - LABEL_ABOVE - LABEL_BELOW) / (2 * (1 + RING_AMP))
    expect(tall.R).toBeGreaterThan(Math.max(20, wouldBe))
  })
  it('lifts the ring by the bottom safe area', () => {
    expect(ringGeometry(390, 844, 200, 34).cy).toBeLessThan(ringGeometry(390, 844, 200, 0).cy)
  })
})
