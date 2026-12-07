// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { installClientErrorReporting, reportClientError, resetClientErrorReporting } from './errors'

let beacons: { url: string, body: string }[]

beforeEach(() => {
  beacons = []
  Object.defineProperty(navigator, 'sendBeacon', {
    configurable: true,
    value: vi.fn((url: string, blob: Blob) => {
      void blob.text().then(body => beacons.push({ url, body }))
      return true
    }),
  })
})
afterEach(() => { resetClientErrorReporting(); history.replaceState(null, '', '/') })
const flush = () => new Promise(r => setTimeout(r, 0))

describe('client error reports', () => {
  it('send nothing until reporting is installed', async () => {
    reportClientError('lens', 'boom')
    await flush()
    expect(beacons).toEqual([])
  })
  it('post only the kind, the view and a short message to this site', async () => {
    history.replaceState(null, '', '/#graph')
    installClientErrorReporting()
    reportClientError('lens', 'graph view failed to load: x'.padEnd(500, '!'))
    await flush()
    expect(beacons).toHaveLength(1)
    expect(beacons[0]!.url).toBe('/api/client-error')
    const sent = JSON.parse(beacons[0]!.body)
    expect(Object.keys(sent).sort()).toEqual(['kind', 'msg', 'route'])
    expect(sent.kind).toBe('lens')
    expect(sent.route).toBe('graph')
    expect(sent.msg.length).toBe(300)
  })
  it('reports a repeated message once and at most five distinct ones per page', async () => {
    installClientErrorReporting()
    for (let i = 0; i < 3; i++) reportClientError('ws', 'same')
    for (let i = 0; i < 10; i++) reportClientError('error', `distinct ${i}`)
    await flush()
    expect(beacons).toHaveLength(5)
  })
  it('ignores browser noise and other origins\' script errors', async () => {
    installClientErrorReporting()
    reportClientError('error', 'ResizeObserver loop completed with undelivered notifications.')
    reportClientError('error', 'Script error.')
    window.dispatchEvent(new ErrorEvent('error', { message: 'from an extension', filename: 'chrome-extension://abc/x.js' }))
    await flush()
    expect(beacons).toEqual([])
  })
  it('catches window errors and unhandled rejections from this site', async () => {
    installClientErrorReporting()
    window.dispatchEvent(new ErrorEvent('error', { message: 'ours', filename: location.origin + '/assets/a.js' }))
    const rej = new Event('unhandledrejection') as Event & { reason: unknown }
    rej.reason = new Error('rejected')
    window.dispatchEvent(rej)
    await flush()
    expect(beacons.map(b => JSON.parse(b.body).kind).sort()).toEqual(['error', 'rejection'])
  })
  it('falls back to fetch and never throws when sendBeacon is missing', async () => {
    Object.defineProperty(navigator, 'sendBeacon', { configurable: true, value: undefined })
    const fetchFn = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchFn)
    installClientErrorReporting()
    expect(() => reportClientError('ws', 'x')).not.toThrow()
    expect(fetchFn).toHaveBeenCalledWith('/api/client-error', expect.objectContaining({ method: 'POST', keepalive: true }))
    vi.unstubAllGlobals()
  })
})
