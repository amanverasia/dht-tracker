import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, getTop, reportTorrent } from './api'
import { API_TIMEOUT_MS } from './config'

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

// A fetch that never answers but honours its abort signal.
const hang = () => vi.fn((_url: string, init?: RequestInit) => new Promise<Response>((_res, rej) => {
  if (init?.signal?.aborted) rej(new DOMException('aborted', 'AbortError'))
  init?.signal?.addEventListener('abort', () => rej(new DOMException('aborted', 'AbortError')))
}))

describe('api', () => {
  it('times out a request that never answers', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', hang())
    const p = getTop(5).catch((e: unknown) => e)
    await vi.advanceTimersByTimeAsync(API_TIMEOUT_MS)
    expect(await p).toMatchObject({ name: 'AbortError' })
  })
  it('lets the caller abort', async () => {
    vi.stubGlobal('fetch', hang())
    const ctrl = new AbortController()
    const p = getTop(5, ctrl.signal).catch((e: unknown) => e)
    ctrl.abort()
    expect(await p).toMatchObject({ name: 'AbortError' })
  })
  it('rejects at once for an already-aborted signal', async () => {
    vi.stubGlobal('fetch', hang())
    const ctrl = new AbortController()
    ctrl.abort()
    await expect(getTop(5, ctrl.signal)).rejects.toMatchObject({ name: 'AbortError' })
  })
  it('carries the status and Retry-After of an HTTP error', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 429, headers: { 'Retry-After': '12' } })))
    const e = await getTop(5).catch((x: unknown) => x)
    expect(e).toBeInstanceOf(ApiError)
    expect(e).toMatchObject({ status: 429, retryAfter: 12 })
  })
  it('has no retryAfter when the header is absent or junk', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 503, headers: { 'Retry-After': 'soon' } })))
    expect(await getTop(5).catch((x: unknown) => x)).toMatchObject({ status: 503, retryAfter: undefined })
  })
  it('reports with a timeout too', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', hang())
    const p = reportTorrent('a'.repeat(40), 'other').catch((e: unknown) => e)
    await vi.advanceTimersByTimeAsync(API_TIMEOUT_MS)
    expect(await p).toMatchObject({ name: 'AbortError' })
  })
})
