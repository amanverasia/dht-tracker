import { describe, expect, it } from 'vitest'
import { summarizeWeather } from './weather'

const uniformNodes = new Array<number>(360).fill(10)

describe('summarizeWeather', () => {
  it('reports waiting state when telemetry is missing', () => {
    const res = summarizeWeather(undefined)
    expect(res.hasData).toBe(false)
    expect(res.topSlice).toBeUndefined()
  })

  it('highlights hosting / BEP42 slice anomalies cleanly', () => {
    const res = summarizeWeather({
      at: 100,
      nodes: uniformNodes,
      skewScore: 42,
      cv: 0.41,
      hotSlices: [180],
      anomalies: [{ slice: 180, nodes: 140, zScore: 4.8, hostingPct: 82, bep42Pct: 45 }],
      weather: 'Hosting cluster spike around slice 180.',
    })
    expect(res.isUniform).toBe(false)
    expect(res.topSlice).toBe(180)
    expect(res.pillText).toContain('slice 180')
    expect(res.pillText).toContain('82% hosting')
    expect(res.pillText).toContain('55% non-BEP42')
    expect(res.headline).toContain('Hosting cluster spike')
  })

  it('falls back to uniform summary when no hot slices exceed threshold', () => {
    const res = summarizeWeather({ at: 100, nodes: uniformNodes, skewScore: 2, cv: 0.03 })
    expect(res.isUniform).toBe(true)
    expect(res.pillText).toContain('uniform')
    expect(res.topSlice).toBeUndefined()
  })
})
