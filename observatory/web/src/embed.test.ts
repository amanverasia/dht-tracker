// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { drawRing, mountEmbed, themeFrom } from './embed'

afterEach(() => { vi.useRealTimers(); document.body.replaceChildren(); delete document.documentElement.dataset.theme })

const frame = { type: 'state', lite: true, at: 1, kpi: { nodesAlive: 12_345, nodesSeen48h: 1, torrentsInWindow: 987_654, bytesIndexed: 3e12, queriesPerSec: 800, responseRate: 0.4, funnel: { discovered: 0, fetched: 0, failed: 0 } }, ring: { slices: [255, 0, 128] } }
const ok = (body: unknown = frame) => vi.fn(async (_url: string) => new Response(JSON.stringify(body), { status: 200 }))

describe('themeFrom', () => {
  it('reads ?theme=light|dark and ignores anything else', () => {
    expect(themeFrom('?theme=dark')).toBe('dark')
    expect(themeFrom('?a=1&theme=light')).toBe('light')
    expect(themeFrom('?theme=<script>')).toBeUndefined()
    expect(themeFrom('')).toBeUndefined()
  })
})

describe('embed card', () => {
  const stub = () => {
    const ctx = new Proxy({}, { get: () => () => {}, set: () => true })
    HTMLCanvasElement.prototype.getContext = vi.fn(() => ctx) as never
    ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
  }
  it('shows the headline numbers from the cached lite frame, never a socket', async () => {
    stub()
    const fetchFn = ok()
    const root = document.createElement('div')
    document.body.append(root)
    const card = mountEmbed(root, { fetchFn: fetchFn as never, search: '?theme=dark' })
    await vi.waitFor(() => expect(root.querySelector('dd')!.textContent).toBe('12.3k'))
    expect(fetchFn.mock.calls.map(c => c[0])).toEqual(['/api/live?lite=1'])
    const dd = [...root.querySelectorAll('dd')].map(d => d.textContent)
    expect(dd).toEqual(['12.3k', '987.7k', '3.0 TB', '800'])
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(root.querySelector('.dot')!.getAttribute('data-state')).toBe('live')
    expect(root.querySelector('canvas')!.getAttribute('aria-label')).toContain('12.3k nodes alive')
    const link = root.querySelector<HTMLAnchorElement>('h1 a')!
    expect(link.href).toBe('https://dht-tracker.esdy.cc/')
    expect(link.rel).toContain('noopener')
    card.destroy()
    expect(root.querySelector('.card')).toBeNull()
  })
  it('says it is offline when the API fails, and recovers on the next poll', async () => {
    stub()
    vi.useFakeTimers()
    let up = false
    const fetchFn = vi.fn(async () => (up ? new Response(JSON.stringify(frame), { status: 200 }) : new Response('no', { status: 503 })))
    const root = document.createElement('div')
    document.body.append(root)
    const card = mountEmbed(root, { fetchFn: fetchFn as never, search: '' })
    await vi.advanceTimersByTimeAsync(0)
    expect(root.querySelector('.dot')!.getAttribute('data-state')).toBe('offline')
    expect(root.querySelector('dd')!.textContent).toBe('—')
    up = true
    await vi.advanceTimersByTimeAsync(5000)
    expect(root.querySelector('.dot')!.getAttribute('data-state')).toBe('live')
    card.destroy()
  })
  it('draws a bar for each busy slice of the mini ring', () => {
    const calls: string[] = []
    const ctx = new Proxy({}, { get: (_t, k) => (...a: unknown[]) => { calls.push(`${String(k)}`); void a }, set: () => true }) as unknown as CanvasRenderingContext2D
    drawRing(ctx, [255, 0, 128, 1], 120, '#000', '#00f')
    expect(calls.filter(c => c === 'moveTo').length).toBe(2)
    expect(calls).toContain('arc')
  })
})
