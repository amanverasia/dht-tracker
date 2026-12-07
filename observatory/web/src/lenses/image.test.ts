// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest'
import { draw, fileName, IMAGE_H, IMAGE_W, render, stamp } from './image'

const src = {
  canvas: {} as CanvasImageSource,
  crop: { cx: 400, cy: 300, half: 250 },
  kpi: { nodesAlive: 12_345, nodesSeen48h: 1, torrentsInWindow: 987_654, bytesIndexed: 3e12, queriesPerSec: 800, responseRate: 0.4, funnel: { discovered: 0, fetched: 0, failed: 0 } },
  at: new Date(Date.UTC(2026, 10, 24, 15, 12, 30)),
  colors: { bg: '#fff', ink: '#000', muted: '#666', rust: '#c00' },
  note: 'highlighting slice 12',
}

describe('image', () => {
  it('names the file and the moment in UTC', () => {
    expect(stamp(src.at)).toBe('2026-11-24 15:12 UTC')
    expect(fileName(src.at)).toBe('dht-observatory-2026-11-24T1512Z.png')
  })
  it('draws the ring crop, the title, the time and the headline numbers', () => {
    const texts: string[] = []
    const drawImage = vi.fn()
    const ctx = new Proxy({ fillText: (t: string) => { texts.push(t) }, drawImage, fillRect: vi.fn() }, { get: (t, k) => (k in t ? (t as any)[k] : () => {}), set: () => true }) as unknown as CanvasRenderingContext2D
    draw(ctx, src)
    expect(drawImage).toHaveBeenCalledWith(src.canvas, 150, 50, 500, 500, 40, 40, 680, 680)
    for (const want of ['DHT Tracker', '12.3k', '987.7k', '3.0 TB', '800', '2026-11-24 15:12 UTC', 'highlighting slice 12', 'dht-tracker.esdy.cc']) expect(texts).toContain(want)
  })
  it('renders at a fixed size, and gives up without a 2D canvas', () => {
    const cv = document.createElement('canvas')
    cv.getContext = (() => null) as never
    expect(render(src, () => cv)).toBeUndefined()
    expect([cv.width, cv.height]).toEqual([IMAGE_W, IMAGE_H])
  })
})
