import { describe, expect, it } from 'vitest'
import { BACKOFF_MAX, BACKOFF_MIN, JITTER, jitter } from './config'

describe('jitter', () => {
  it('is exact at the midpoint and spans ±30% at the ends', () => {
    expect(jitter(1000, () => 0.5)).toBe(1000)
    expect(jitter(1000, () => 0)).toBe(1000 * (1 - JITTER))
    expect(jitter(1000, () => 0.999999)).toBe(1300)
  })
  it('stays within ±30% for random inputs and is never negative', () => {
    for (const base of [BACKOFF_MIN, 2000, BACKOFF_MAX]) {
      for (let i = 0; i < 200; i++) {
        const v = jitter(base)
        expect(v).toBeGreaterThanOrEqual(Math.floor(base * (1 - JITTER)))
        expect(v).toBeLessThanOrEqual(Math.ceil(base * (1 + JITTER)))
      }
    }
    expect(jitter(0)).toBe(0)
  })
})
