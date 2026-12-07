// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { nightPolygon, solarCaption, subsolarPoint, terminatorLine } from './solar'
import { worldMap } from './charts'

afterEach(() => { vi.restoreAllMocks() })

describe('solar geometry', () => {
  it('places the subsolar point near the tropics on solstices and equator on equinox', () => {
    // 2026-06-21 12:00 UTC (northern summer solstice)
    const june = subsolarPoint(Date.UTC(2026, 5, 21, 12, 0, 0) / 1000)
    expect(june.lat).toBeGreaterThan(23)
    expect(Math.abs(june.lon)).toBeLessThan(5)

    // 2026-12-21 12:00 UTC (northern winter solstice)
    const dec = subsolarPoint(Date.UTC(2026, 11, 21, 12, 0, 0) / 1000)
    expect(dec.lat).toBeLessThan(-23)
    expect(Math.abs(dec.lon)).toBeLessThan(5)

    // 2026-03-20 18:00 UTC (equinox, noon near 90W)
    const eq = subsolarPoint(Date.UTC(2026, 2, 20, 18, 0, 0) / 1000)
    expect(Math.abs(eq.lat)).toBeLessThan(1.5)
    expect(eq.lon).toBeGreaterThan(-95)
    expect(eq.lon).toBeLessThan(-85)
  })

  it('builds closed night polygon, terminator curve, and caption', () => {
    const t = Date.UTC(2026, 10, 26, 12, 0, 0) / 1000
    const night = nightPolygon(t)
    const ring = night.features[0]?.geometry.coordinates[0]
    expect(ring?.length).toBeGreaterThan(30)
    expect(ring?.[0]).toEqual(ring?.[ring.length - 1])

    const term = terminatorLine(t)
    expect(term.features[0]?.geometry.coordinates.length).toBeGreaterThan(30)
    expect(solarCaption(t)).toContain('Solar terminator shown')
  })

  it('renders worldMap with solar terminator overlay cleanly', () => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(() => ({
      fillStyle: '',
      fillRect: () => {},
      createImageData: (w: number, h: number) => ({ data: new Uint8ClampedArray(w * h * 4) }),
      putImageData: () => {},
    }) as unknown as CanvasRenderingContext2D)
    const t = Date.UTC(2026, 10, 26, 12, 0, 0) / 1000
    const el = worldMap([{ key: 'DE', label: 'Germany', count: 100 }], [{ key: 'Berlin', count: 20, lat: 52.5, lon: 13.4 }], {
      width: 640,
      title: 'Where the network lives',
      terminatorAt: t,
    })
    expect(el.querySelectorAll('path').length).toBeGreaterThan(5)
    expect(el.querySelectorAll('circle').length).toBeGreaterThanOrEqual(2)

    document.documentElement.dataset.theme = 'dark'
    try {
      const darkEl = worldMap([{ key: 'DE', label: 'Germany', count: 100 }], [], { terminatorAt: t })
      const night = darkEl.querySelector('[fill="#000"]')
      expect(night).not.toBeNull()
      expect(night?.getAttribute('fill-opacity')).toBe('0.5')
    } finally {
      delete document.documentElement.dataset.theme
    }
  })
})
