// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { connect, decodeFrame } from './live'
import { Store } from './store'
import { must } from './must'

class FakeWS {
  static instances: FakeWS[] = []
  onopen: (() => void) | null = null
  onmessage: ((e: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  constructor(public url: string) { FakeWS.instances.push(this) }
  close() { this.closed = true }
  open() { this.onopen?.() }
  send(data: string) { this.onmessage?.({ data }) }
  drop() { this.onclose?.() }
  refuse() { this.onerror?.(); this.onclose?.() }
}

const stateJSON = JSON.stringify({ type: 'state', at: 1, kpi: { nodesAlive: 5, nodesSeen48h: 0, torrentsInWindow: 0, bytesIndexed: 0, queriesPerSec: 0, responseRate: 0, funnel: { discovered: 0, fetched: 0, failed: 0 } },
  spark: { queries: [], discovered: [], responseRate: [] }, ring: { slices: [], chords: [], ticks: [] }, graph: { nodes: [], edges: [] }, feed: [] })

describe('connect', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => vi.useRealTimers())

  it('goes live on open and applies messages', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    expect(store.status).toBe('live')
    ws.send(stateJSON)
    expect(store.state.kpi.nodesAlive).toBe(5)
    c.stop()
  })

  it('reconnects with growing backoff after a drop', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    must(FakeWS.instances[0]).open()
    must(FakeWS.instances[0]).drop()
    expect(store.status).toBe('reconnecting')
    vi.advanceTimersByTime(999)
    expect(FakeWS.instances.length).toBe(1)
    vi.advanceTimersByTime(1)
    expect(FakeWS.instances.length).toBe(2)
    must(FakeWS.instances[1]).drop() // dropped again before ever opening → longer wait
    vi.advanceTimersByTime(1999)
    expect(FakeWS.instances.length).toBe(2)
    vi.advanceTimersByTime(1)
    expect(FakeWS.instances.length).toBe(3)
    c.stop()
  })

  it('falls back to polling when the socket is refused, and retries the socket later', async () => {
    const store = new Store()
    const fetchFn = vi.fn(async () => ({ ok: true, json: async () => JSON.parse(stateJSON) }))
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: fetchFn as any })
    must(FakeWS.instances[0]).refuse()
    expect(store.status).toBe('polling')
    await vi.advanceTimersByTimeAsync(2000)
    expect(fetchFn).toHaveBeenCalled()
    expect(store.state.kpi.nodesAlive).toBe(5)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeWS.instances.length).toBeGreaterThan(1)
    c.stop()
    const calls = fetchFn.mock.calls.length
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchFn.mock.calls.length).toBe(calls) // stop() halts polling
  })

  it('keeps retrying the socket every minute while polling', async () => {
    const store = new Store()
    const fetchFn = vi.fn(async () => ({ ok: true, json: async () => JSON.parse(stateJSON) }))
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: fetchFn as any })
    must(FakeWS.instances[0]).refuse()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeWS.instances.length).toBe(2)
    must(FakeWS.instances[1]).refuse()
    expect(store.status).toBe('busy') // polls are answered, only the socket is refused
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeWS.instances.length).toBe(3)
    must(FakeWS.instances[2]).open()
    expect(store.status).toBe('live')
    const calls = fetchFn.mock.calls.length
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchFn.mock.calls.length).toBe(calls) // opening the socket halts polling
    c.stop()
  })

  it('polls while reconnects after a drop are refused, still backing off', async () => {
    const store = new Store()
    const fetchFn = vi.fn(async () => ({ ok: true, json: async () => JSON.parse(stateJSON) }))
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: fetchFn as any })
    must(FakeWS.instances[0]).open()
    must(FakeWS.instances[0]).drop()
    await vi.advanceTimersByTimeAsync(1000)
    must(FakeWS.instances[1]).refuse()
    expect(store.status).toBe('polling')
    await vi.advanceTimersByTimeAsync(1999)
    expect(fetchFn).toHaveBeenCalled()
    expect(store.state.kpi.nodesAlive).toBe(5)
    expect(FakeWS.instances.length).toBe(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(FakeWS.instances.length).toBe(3)
    c.stop()
  })

  it('decodes the packed graph of a socket frame', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    const packed = JSON.parse(stateJSON)
    packed.graph = { nodes: [['aaaa0001', 3, 'DE', 0, 1], ['aaaa0002', 9, 'NL', 0, 0]], orgs: ['Hetzner'], clients: ['unknown', 'libtorrent'], edges: [[0, 1]] }
    ws.send(JSON.stringify(packed))
    expect(store.state.nodes.get('aaaa0001')).toEqual({ id: 'aaaa0001', angle: 3, country: 'DE', asOrg: 'Hetzner', client: 'libtorrent' })
    expect(store.state.nodes.get('aaaa0002')?.client).toBe('unknown')
    expect([...store.state.edges.values()]).toEqual([['aaaa0001', 'aaaa0002']])
    c.stop()
  })
})

describe('staleness watchdog (#20)', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => vi.useRealTimers())

  it('reconnects at once after 10 s without a frame on an open socket', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    ws.send(stateJSON)
    vi.advanceTimersByTime(9_000)
    expect(FakeWS.instances.length).toBe(1)
    vi.advanceTimersByTime(1_000)
    expect(ws.closed).toBe(true)
    expect(FakeWS.instances.length).toBe(2)
    expect(store.status).toBe('reconnecting')
    must(FakeWS.instances[1]).open()
    expect(store.status).toBe('live')
    c.stop()
  })

  it('leaves a socket alone while frames keep arriving', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    for (let i = 0; i < 30; i++) { vi.advanceTimersByTime(1_000); ws.send(stateJSON) }
    expect(ws.closed).toBe(false)
    expect(FakeWS.instances.length).toBe(1)
    c.stop()
  })

  it('checks as soon as the tab becomes visible again', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    // A laptop asleep: timers did not run, but the clock moved on.
    vi.setSystemTime(Date.now() + 60_000)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(ws.closed).toBe(true)
    expect(FakeWS.instances.length).toBe(2)
    c.stop()
  })

  it('stops watching after stop()', () => {
    const store = new Store()
    const c = connect(store, { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5, fetchFn: vi.fn() as any })
    must(FakeWS.instances[0]).open()
    c.stop()
    vi.advanceTimersByTime(30_000)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(FakeWS.instances.length).toBe(1)
  })
})

describe('decodeFrame', () => {
  it('resolves edge endpoints given as ids from earlier frames', () => {
    const f = decodeFrame({ type: 'delta', graph: { nodes: [['bbbb0001', 0, '', 0, 0]], orgs: [''], clients: ['unknown'], edges: [[0, 'aaaa0009']], expired: ['cccc0001'] } })
    expect(f.graph.edges).toEqual([['bbbb0001', 'aaaa0009']])
    expect(f.graph.expired).toEqual(['cccc0001'])
  })

  it('drops nodes and edges that point outside the frame tables', () => {
    const f = decodeFrame({ type: 'delta', graph: { nodes: [['bbbb0001', 0, '', 5, 0], ['bbbb0002', 0, '', 0, 0]], orgs: ['x'], clients: ['y'], edges: [[0, 7], [1, 1]] } })
    expect(f.graph.nodes.map(n => n.id)).toEqual(['bbbb0002'])
    expect(f.graph.edges).toEqual([['bbbb0002', 'bbbb0002']])
  })

  it('keeps a frame without a graph usable', () => {
    const f = decodeFrame({ type: 'state', lite: true })
    expect(f.graph).toEqual({ nodes: [], edges: [] })
  })
})

const base = { wsUrl: 'ws://x/ws', pollUrl: '/api/live', WS: FakeWS as any, random: () => 0.5 }
const okPoll = () => vi.fn(async () => ({ ok: true, json: async () => JSON.parse(stateJSON) }))

describe('reconnect jitter and stuck sockets', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => vi.useRealTimers())

  it('spreads the first reconnect by ±30%', () => {
    for (const [rnd, wait] of [[0, 700], [0.999999, 1300]] as const) {
      FakeWS.instances = []
      const store = new Store()
      const c = connect(store, { ...base, random: () => rnd, fetchFn: vi.fn() as any })
      must(FakeWS.instances[0]).open()
      must(FakeWS.instances[0]).drop()
      vi.advanceTimersByTime(wait - 1)
      expect(FakeWS.instances.length).toBe(1)
      vi.advanceTimersByTime(1)
      expect(FakeWS.instances.length).toBe(2)
      c.stop()
    }
  })

  it('closes a socket stuck CONNECTING after 8 s and falls back to polling', async () => {
    const store = new Store()
    const c = connect(store, { ...base, fetchFn: okPoll() as any })
    const ws = must(FakeWS.instances[0])
    await vi.advanceTimersByTimeAsync(7_999)
    expect(ws.closed).toBe(false)
    await vi.advanceTimersByTimeAsync(1)
    expect(ws.closed).toBe(true)
    expect(store.status === 'polling' || store.status === 'busy').toBe(true)
    c.stop()
  })

  it('does not treat an opened socket as stuck', async () => {
    const c = connect(new Store(), { ...base, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    for (let i = 0; i < 20; i++) { await vi.advanceTimersByTimeAsync(1_000); ws.send(stateJSON) }
    expect(ws.closed).toBe(false)
    c.stop()
  })
})

describe('frame validation', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => vi.useRealTimers())

  it('drops a malformed frame whole instead of half-applying it', () => {
    const store = new Store()
    const c = connect(store, { ...base, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    ws.send(stateJSON)
    const at = store.state.at
    ws.send(JSON.stringify({ type: 'delta', at: 99, kpi: { nodesAlive: 77 } })) // no spark or ring
    ws.send(JSON.stringify({ type: 'nonsense', kpi: {}, spark: {}, ring: {} }))
    ws.send(JSON.stringify({ at: 5 }))
    ws.send('null')
    expect(store.state.at).toBe(at)
    expect(store.state.kpi.nodesAlive).toBe(5)
    c.stop()
  })
  it('validFrame needs a type, kpi, spark and ring', async () => {
    const { validFrame } = await import('./live')
    expect(validFrame(JSON.parse(stateJSON))).toBe(true)
    expect(validFrame({ type: 'state' })).toBe(false)
    expect(validFrame(null)).toBe(false)
  })
})

describe('offline status and Retry now', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => vi.useRealTimers())

  it('says "busy" while polls work but the socket is refused', async () => {
    const store = new Store()
    const c = connect(store, { ...base, fetchFn: okPoll() as any })
    must(FakeWS.instances[0]).refuse()
    await vi.advanceTimersByTimeAsync(0)
    expect(store.status).toBe('busy')
    c.stop()
  })

  it('goes offline after three failures in a row, and recovers when a poll answers', async () => {
    const store = new Store()
    let up = false
    const fetchFn = vi.fn(async () => { if (!up) throw new Error('network down'); return { ok: true, json: async () => JSON.parse(stateJSON) } })
    const c = connect(store, { ...base, fetchFn: fetchFn as any })
    must(FakeWS.instances[0]).refuse() // failure 1
    await vi.advanceTimersByTimeAsync(0) // poll fails: 2
    expect(store.status).toBe('polling')
    await vi.advanceTimersByTimeAsync(2000) // 3
    expect(store.status).toBe('offline')
    up = true
    await vi.advanceTimersByTimeAsync(2000)
    expect(store.status).toBe('busy')
    expect(store.state.kpi.nodesAlive).toBe(5)
    c.stop()
  })

  it('retry() reconnects at once and clears the failure count', async () => {
    const store = new Store()
    const c = connect(store, { ...base, fetchFn: vi.fn(async () => { throw new Error('down') }) as any })
    must(FakeWS.instances[0]).refuse()
    await vi.advanceTimersByTimeAsync(4000)
    expect(store.status).toBe('offline')
    const n = FakeWS.instances.length
    c.retry()
    expect(FakeWS.instances.length).toBe(n + 1)
    expect(store.status).toBe('reconnecting')
    must(FakeWS.instances[n]).open()
    expect(store.status).toBe('live')
    c.stop()
  })
})

describe('hidden tabs', () => {
  beforeEach(() => { vi.useFakeTimers(); FakeWS.instances = [] })
  afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

  it('closes the socket after a minute hidden and reconnects when visible again', () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    const store = new Store()
    const c = connect(store, { ...base, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    ws.send(stateJSON)
    hidden.mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    vi.advanceTimersByTime(59_000)
    expect(ws.closed).toBe(false)
    vi.advanceTimersByTime(1_000)
    expect(ws.closed).toBe(true)
    vi.advanceTimersByTime(120_000)
    expect(FakeWS.instances.length).toBe(1) // nothing reconnects while hidden
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(FakeWS.instances.length).toBe(2)
    must(FakeWS.instances[1]).open()
    expect(store.status).toBe('live')
    c.stop()
  })

  it('a short absence leaves the socket alone', () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    const c = connect(new Store(), { ...base, fetchFn: vi.fn() as any })
    const ws = must(FakeWS.instances[0])
    ws.open()
    ws.send(stateJSON)
    document.dispatchEvent(new Event('visibilitychange'))
    vi.advanceTimersByTime(5_000)
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    for (let i = 0; i < 30; i++) { vi.advanceTimersByTime(1_000); ws.send(stateJSON) }
    expect(ws.closed).toBe(false)
    expect(FakeWS.instances.length).toBe(1)
    c.stop()
  })

  it('stops polling after a minute hidden', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    const fetchFn = okPoll()
    const c = connect(new Store(), { ...base, fetchFn: fetchFn as any })
    must(FakeWS.instances[0]).refuse()
    await vi.advanceTimersByTimeAsync(2000)
    hidden.mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60_000)
    const calls = fetchFn.mock.calls.length
    const sockets = FakeWS.instances.length
    await vi.advanceTimersByTimeAsync(120_000)
    expect(fetchFn.mock.calls.length).toBe(calls)
    expect(FakeWS.instances.length).toBe(sockets)
    c.stop()
  })
})
