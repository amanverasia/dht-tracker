import type { FeedItem, Frame, GraphNode, KPI, Spark } from './types'

const SPARK_MAX = 120
const FEED_MAX = 50
const NODES_MAX = 10_000
const FX_TTL = 5000

export interface LiveState {
  ready: boolean
  at: number
  kpi: KPI
  spark: Spark
  slices: number[]
  nodes: Map<string, GraphNode>
  edges: Map<string, [string, string]>
  feed: FeedItem[]
}

// polling: the socket is down and the page is fed by polling. busy: the
// server answers polls but refuses the socket (viewer cap). offline: nothing
// has answered for several attempts in a row.
export type Status = 'connecting' | 'live' | 'polling' | 'busy' | 'reconnecting' | 'offline'

const zeroKPI = (): KPI => ({ nodesAlive: 0, nodesSeen48h: 0, torrentsInWindow: 0, bytesIndexed: 0, queriesPerSec: 0, responseRate: 0, funnel: { discovered: 0, fetched: 0, failed: 0 } })

// capNodes drops the oldest-inserted nodes beyond NODES_MAX, adding their IDs to gone.
function capNodes(nodes: Map<string, GraphNode>, gone: Set<string>): Set<string> {
  while (nodes.size > NODES_MAX) {
    const oldest = nodes.keys().next().value as string
    nodes.delete(oldest)
    gone.add(oldest)
  }
  return gone
}

function dropEdgesOf(edges: Map<string, [string, string]>, gone: Set<string>) {
  if (gone.size) for (const [k, [a, b]] of edges) if (gone.has(a) || gone.has(b)) edges.delete(k)
}

export class Store {
  state: LiveState = { ready: false, at: 0, kpi: zeroKPI(), spark: { queries: [], discovered: [], responseRate: [] }, slices: new Array(360).fill(0), nodes: new Map(), edges: new Map(), feed: [] }
  fx = { chords: [] as { a: number; b: number; born: number }[], ticks: [] as { s: number; born: number }[], arrivals: new Set<string>() }
  status: Status = 'connecting'
  // When (ms) the last frame was applied; 0 before the first.
  lastFrameAt = 0
  // graphVersion moves whenever nodes or edges change, so the graph lens can
  // skip rebuilding its GPU buffers when nothing did.
  graphVersion = 0
  feedRevision = 0
  private subs = new Set<() => void>()

  subscribe(fn: () => void): () => void {
    this.subs.add(fn)
    return () => this.subs.delete(fn)
  }

  private emit() { for (const fn of this.subs) fn() }

  setStatus(s: Status) {
    if (s !== this.status) { this.status = s; this.emit() }
  }

  apply(f: Frame, nowMs: number) {
    if (f.type === 'state') this.applyState(f)
    else if (this.state.ready) this.applyDelta(f, nowMs)
    else return
    this.lastFrameAt = nowMs
    this.fx.chords = this.fx.chords.filter(c => nowMs - c.born < FX_TTL)
    this.fx.ticks = this.fx.ticks.filter(t => nowMs - t.born < FX_TTL)
    this.emit()
  }

  private applyState(f: Frame) {
    this.feedRevision = f.feedRevision ?? 0
    // A lite state (polling fallback) carries no graph: keep the one we have.
    let nodes = new Map<string, GraphNode>()
    let edges = new Map<string, [string, string]>()
    if (f.lite) {
      nodes = this.state.nodes
      edges = this.state.edges
    } else {
      for (const n of f.graph.nodes ?? []) nodes.set(n.id, n)
      for (const e of f.graph.edges ?? []) edges.set(e[0] + '>' + e[1], e)
      dropEdgesOf(edges, capNodes(nodes, new Set()))
      this.graphVersion++
    }
    this.state = {
      ready: true, at: f.at, kpi: f.kpi,
      spark: { queries: [...(f.spark.queries ?? [])], discovered: [...(f.spark.discovered ?? [])], responseRate: [...(f.spark.responseRate ?? [])] },
      slices: f.ring.slices?.length ? f.ring.slices : new Array(360).fill(0),
      nodes, edges, feed: (f.feed ?? []).slice(0, FEED_MAX),
    }
    this.fx.arrivals.clear()
  }

  private applyDelta(f: Frame, nowMs: number) {
    const s = this.state
    s.at = f.at
    s.kpi = f.kpi
    if (f.ring.slices?.length) s.slices = f.ring.slices
    const push = (arr: { t: number; v: number }[], pts: { t: number; v: number }[] | undefined) => {
      for (const p of pts ?? []) arr.push(p)
      if (arr.length > SPARK_MAX) arr.splice(0, arr.length - SPARK_MAX)
    }
    push(s.spark.queries, f.spark.queries)
    push(s.spark.discovered, f.spark.discovered)
    push(s.spark.responseRate, f.spark.responseRate)
    for (const [a, b] of f.ring.chords ?? []) this.fx.chords.push({ a, b, born: nowMs })
    for (const t of f.ring.ticks ?? []) this.fx.ticks.push({ s: t, born: nowMs })

    for (const n of f.graph.nodes ?? []) s.nodes.set(n.id, n)
    for (const e of f.graph.edges ?? []) s.edges.set(e[0] + '>' + e[1], e)
    const gone = new Set(f.graph.expired ?? [])
    for (const id of gone) s.nodes.delete(id)
    dropEdgesOf(s.edges, capNodes(s.nodes, gone))
    if (f.graph.nodes?.length || f.graph.edges?.length || gone.size) this.graphVersion++

    if ((f.feedRevision ?? 0) !== this.feedRevision) {
      this.feedRevision = f.feedRevision ?? 0
      s.feed = (f.feed ?? []).slice(0, FEED_MAX)
      this.fx.arrivals.clear()
    } else if (f.feed?.length) {
      this.fx.arrivals = new Set(f.feed.map(x => x.infohash))
      s.feed = [...[...f.feed].reverse(), ...s.feed].slice(0, FEED_MAX)
    } else {
      this.fx.arrivals.clear()
    }
  }
}
