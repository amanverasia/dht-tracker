import { describe, expect, it } from 'vitest'
import { Store } from './store'
import type { Frame } from './types'

const kpi = { nodesAlive: 1, nodesSeen48h: 2, torrentsInWindow: 3, bytesIndexed: 4, queriesPerSec: 5, responseRate: 0.5, funnel: { discovered: 1, fetched: 1, failed: 0 } }
const item = (ih: string) => ({ infohash: ih, name: ih, size: 1, files: 1, category: 'video', seeders: 0, leechers: 0, at: 1 })

function state(): Frame {
  return {
    type: 'state', at: 10, kpi, spark: { queries: [{ t: 9, v: 1 }], discovered: [], responseRate: [] },
    ring: { slices: new Array(360).fill(0), chords: [], ticks: [] },
    graph: { nodes: [{ id: 'aaaa0001', angle: 1, country: 'DE', asOrg: 'X', client: 'libtorrent 2.0' }, { id: 'aaaa0002', angle: 2, country: 'NL', asOrg: 'Y', client: 'unknown' }], edges: [['aaaa0001', 'aaaa0002']] },
    feed: [item('f1')],
  }
}
function delta(over: Partial<Frame> = {}): Frame {
  return { type: 'delta', at: 11, kpi: { ...kpi, nodesAlive: 9 }, spark: { queries: [{ t: 11, v: 3 }], discovered: [{ t: 11, v: 2 }], responseRate: [{ t: 11, v: 0.6 }] },
    ring: { slices: new Array(360).fill(7), chords: [[1, 2]], ticks: [5] }, graph: { nodes: [], edges: [] }, feed: [], ...over }
}

describe('Store', () => {
  it('ignores deltas before the first state', () => {
    const s = new Store()
    s.apply(delta(), 1000)
    expect(s.state.ready).toBe(false)
    expect(s.state.kpi.nodesAlive).toBe(0)
  })
  it('applies state then deltas', () => {
    const s = new Store()
    s.apply(state(), 1000)
    s.apply(delta({ feed: [item('f2')], graph: { nodes: [{ id: 'aaaa0003', angle: 3, country: '', asOrg: '', client: 'unknown' }], edges: [['aaaa0002', 'aaaa0003']], expired: ['aaaa0001'] } }), 2000)
    expect(s.state.kpi.nodesAlive).toBe(9)
    expect(s.state.slices[0]).toBe(7)
    expect(s.state.spark.queries.map(p => p.v)).toEqual([1, 3])
    expect(s.fx.chords).toEqual([{ a: 1, b: 2, born: 2000 }])
    expect(s.fx.ticks).toEqual([{ s: 5, born: 2000 }])
    expect(s.state.feed.map(f => f.infohash)).toEqual(['f2', 'f1'])
    expect(s.fx.arrivals.has('f2')).toBe(true)
    expect([...s.state.nodes.keys()].sort()).toEqual(['aaaa0002', 'aaaa0003'])
    expect([...s.state.edges.values()]).toEqual([['aaaa0002', 'aaaa0003']]) // edge to expired node removed
  })
  it('caps feed, sparks and graph, and prunes old fx', () => {
    const s = new Store()
    s.apply(state(), 0)
    for (let i = 0; i < 200; i++) {
      s.apply(delta({ feed: [item('x' + i)], graph: { nodes: [{ id: 'n' + i, angle: 0, country: '', asOrg: '', client: '' }], edges: [] } }), i * 100)
    }
    expect(s.state.feed.length).toBe(50)
    expect(s.state.spark.queries.length).toBe(120)
    s.apply(delta(), 60_000)
    expect(s.fx.chords.every(c => c.born >= 55_000)).toBe(true)
  })
  it('a new state resets cleanly after a gap', () => {
    const s = new Store()
    s.apply(state(), 0)
    s.apply(delta({ feed: [item('old')] }), 1000)
    const fresh = state()
    fresh.feed = [item('new')]
    s.apply(fresh, 999_000)
    expect(s.state.feed.map(f => f.infohash)).toEqual(['new'])
  })
  it('a lite state keeps the existing graph', () => {
    const s = new Store()
    s.apply(state(), 0)
    const lite = { ...state(), lite: true, graph: { nodes: [], edges: [] } } as Frame
    lite.kpi = { ...kpi, nodesAlive: 42 }
    s.apply(lite, 1)
    expect(s.state.kpi.nodesAlive).toBe(42)
    expect(s.state.nodes.size).toBe(2)
  })
  it('notifies subscribers', () => {
    const s = new Store()
    let n = 0
    const off = s.subscribe(() => n++)
    s.apply(state(), 0)
    s.setStatus('live')
    off()
    s.apply(delta(), 1)
    expect(n).toBe(2)
  })
})

describe('graph version (#53)', () => {
  it('moves only when nodes or edges change', () => {
    const s = new Store()
    const v0 = s.graphVersion
    s.apply(state(), 1000)
    const v1 = s.graphVersion
    expect(v1).not.toBe(v0)
    s.apply(delta(), 1100)
    expect(s.graphVersion).toBe(v1) // no graph in this delta
    s.apply({ ...state(), lite: true, graph: { nodes: [], edges: [] } }, 1200)
    expect(s.graphVersion).toBe(v1) // a lite state keeps the graph
    s.apply(delta({ graph: { nodes: [{ id: 'aaaa0003', angle: 3, country: 'FR', asOrg: 'Z', client: 'x' }], edges: [] } }), 1300)
    const v2 = s.graphVersion
    expect(v2).not.toBe(v1)
    s.apply(delta({ graph: { nodes: [], edges: [], expired: ['aaaa0003'] } }), 1400)
    expect(s.graphVersion).not.toBe(v2)
  })
})

describe('moderation feed revisions', () => {
  it('replaces existing rows and removes blocked hashes without treating changes as arrivals', () => {
    const s = new Store()
    s.apply(state(), 0)
    s.apply(delta({ feed: [item('blocked')] }), 1)
    const masked = { ...item('f1'), name: 'Adult content', masked: true }
    s.apply(delta({ feedRevision: 1, feed: [masked] }), 2)
    expect(s.state.feed).toEqual([masked])
    expect(s.fx.arrivals.size).toBe(0)
    s.apply(delta({ feedRevision: 1, feed: [item('new')] }), 3)
    expect(s.state.feed.map(x => x.infohash)).toEqual(['new', 'f1'])
    s.apply(delta({ feedRevision: 2, feed: [] }), 4)
    expect(s.state.feed).toEqual([])
  })
  it('keeps the moderation revision in polling states', () => {
    const s = new Store()
    s.apply({ ...state(), lite: true, feedRevision: 2 }, 0)
    expect(s.feedRevision).toBe(2)
    s.apply(delta({ feedRevision: 2, feed: [item('new')] }), 1)
    expect(s.state.feed.map(x => x.infohash)).toEqual(['new', 'f1'])
  })
})

describe('null feed and frame time', () => {
  it('accepts feed: null in a state and in a delta', () => {
    const s = new Store()
    s.apply({ ...state(), feed: null }, 0)
    expect(s.state.feed).toEqual([])
    s.apply({ ...state(), type: 'delta', graph: { nodes: [], edges: [] }, feed: null }, 1)
    expect(s.state.feed).toEqual([])
    expect(s.state.ready).toBe(true)
  })
  it('records when the last frame was applied', () => {
    const s = new Store()
    expect(s.lastFrameAt).toBe(0)
    s.apply({ ...state(), type: 'delta' }, 5) // before ready: ignored
    expect(s.lastFrameAt).toBe(0)
    s.apply(state(), 1234)
    expect(s.lastFrameAt).toBe(1234)
  })
})
