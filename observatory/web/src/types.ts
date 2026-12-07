// Mirrors internal/wire. Keep field names identical to the Go JSON tags.
export interface Funnel { discovered: number; fetched: number; failed: number }
export interface KPI {
  nodesAlive: number; nodesSeen48h: number; torrentsInWindow: number; bytesIndexed: number
  queriesPerSec: number; responseRate: number; funnel: Funnel
}
export interface Point { t: number; v: number }
export interface Spark { queries: Point[]; discovered: Point[]; responseRate: Point[] }
export interface Ring { slices: number[]; chords: [number, number][]; ticks: number[] }
export interface GraphNode { id: string; angle: number; country: string; asOrg: string; client: string; hosting?: boolean }
export interface Graph { nodes: GraphNode[]; edges: [string, string][]; expired?: string[] }
// How internal/wire sends a Graph: each node is [id, angle, country, orgIndex,
// clientIndex]; an edge end is a node index in this frame or an earlier id.
export type PackedNode = [string, number, string, number, number]
export interface PackedGraph {
  nodes?: PackedNode[]; orgs?: string[]; clients?: string[]; edges?: [number | string, number | string][]; expired?: string[]; hosting?: number[]
}
export interface FeedItem {
  infohash: string; name: string; size: number; files: number; category: string
  seeders: number; leechers: number; at: number; masked?: boolean
  // false: no scrape answered yet, so seeders/leechers are unknown (missing means known).
  scraped?: boolean
}
export interface Frame { type: 'state' | 'delta'; lite?: boolean; at: number; kpi: KPI; spark: Spark; ring: Ring; graph: Graph; feed: FeedItem[] | null; feedRevision?: number }
export interface File { path: string; size: number }
export interface Torrent {
  infohash: string; name: string; size: number; files: number; category: string; seeders: number; leechers: number
  firstSeen: number; lastSeen: number; masked?: boolean; fileList?: File[]
  scraped?: boolean
}
export interface Bucket { key: string; label?: string; count: number; lat?: number; lon?: number }
export interface Snapshot {
  at: number; countries: Bucket[]; cities: Bucket[]; asns: Bucket[]; clients: Bucket[]; hosting: Bucket[]
  lifetime: Bucket[]; latency: Bucket[]; categories: Bucket[]; extensions: Bucket[]; sizes: Bucket[]
  fileCounts: Bucket[]; swarms: Bucket[]; words: Bucket[]; scripts?: Bucket[]
}
export interface Series { metric: string; points: Point[] }

// Aggregate endpoints (internal/wire/insights.go).
export interface SnapshotTimes { times: number[] }
export interface HistoryPoint { at: number; countries: Bucket[]; clients: Bucket[] }
export interface History { points: HistoryPoint[] }
export interface ASInfo { key: string; org: string; count: number; hosting: boolean; countries: Bucket[]; clients: Bucket[] }
export interface ASNs { at: number; total: number; asns: ASInfo[] }
export interface SliceAnomaly { slice: number; nodes: number; zScore: number; hostingPct: number; bep42Pct: number }
export interface Keyspace {
  at: number; nodes: number[]; total?: number; mean?: number; cv?: number; skewScore?: number; hotSlices?: number[]
  anomalies?: SliceAnomaly[]; weather?: string
}
export interface WireFrame {
  seq: number; at: number; dir: string; method: string; country?: string; client?: string
  bep42: boolean; bep51?: boolean; slice: number; target: number; prefix: string; rttMs?: number
  bencode: string; summary: string
}
export interface WireLog { frames: WireFrame[] }
export interface LookupHop { slice: number; ok: boolean }
export interface LookupTrace { at: number; target: number; hops: LookupHop[] }
export interface Lookups { lookups: LookupTrace[] }
export interface CategoryHour { t: number; counts: Record<string, number> }
export interface Lifetime { category: string; counts: number[]; total: number }
export interface ExtBytes { ext: string; bytes: number; count: number }
export interface TreemapTile { category: string; bytes: number; count: number; exts?: ExtBytes[] }
export interface SwarmHealth { category: string; unscraped: number; dead: number; leechHeavy: number; balanced: number; healthy: number }
export interface SwarmPoint { category: string; size: number; seeders: number; leechers: number }
export interface SourceStat {
  source: string; count: number; bytes: number; avgSize: number; avgSeeders: number; avgLeechers: number; categories: Bucket[]
}
export interface Insights {
  at: number; hours: CategoryHour[]; lifetimeBuckets: string[]; lifetimes: Lifetime[]; treemap: TreemapTile[]
  swarmHealth?: SwarmHealth[]; swarmPoints?: SwarmPoint[]; sources?: SourceStat[]
}
export interface CountryInfo {
  key: string; label: string; count: number; hosting: number; residential: number
  bep51Pct: number; bep42Pct: number; asns: Bucket[]; clients: Bucket[]; cities: Bucket[]
}
export interface Countries { at: number; total: number; countries: CountryInfo[] }
export interface ClientEco {
  key: string; count: number; sharePct: number; bep51Pct: number; bep42Pct: number; hostingPct: number
  lifetimes: number[]; countries: Bucket[]
}
export interface CountryCompliance {
  key: string; label: string; count: number; bep42Pct: number; bep51Pct: number; avgRttMs?: number
}
export interface PrefixLatency { bits: number; count: number; p50Ms: number; p90Ms: number }
export interface HostingLifetimes { hosting: number[]; residential: number[]; unknown: number[] }
export interface Ecosystem {
  at: number; total: number; bep42Pct: number; bep51Pct: number; clients: ClientEco[]; exoticClients: Bucket[]
  compliance: CountryCompliance[]; hostingLifetimes: HostingLifetimes; prefixLatency: PrefixLatency[]
}
export interface CountryCoord { key: string; label: string; lat: number; lon: number; count: number }
export interface CountryFlow { from: string; to: string; count: number }
export interface HostingFlow { from: string; to: string; count: number }
export interface Referrals {
  at: number; windowSeconds: number; total: number; nodes: CountryCoord[]; flows: CountryFlow[]; hosting: HostingFlow[]
}
export interface DailyRollup {
  day: string; nodesAlivePeak: number; nodesAliveAvg: number; nodesSeenAvg: number; torrentsIndexed: number; bytesIndexed: number
  queriesPerSecAvg: number; responseRateAvg: number; bep51Pct: number; bep42Pct: number
  topCountries: Bucket[]; topClients: Bucket[]; topCategories: Bucket[]
}
export interface Archive { days: number; rollups: DailyRollup[] }
export interface SearchFilters {
  category?: string; ext?: string; minSize?: number; maxSize?: number; scraped?: boolean
}
export interface Complaint { category: string; count: number; reasons: string[] }
export interface Leaderboards { window: string; swarms: Torrent[]; large: Torrent[]; complaints: Complaint[] }
export interface NodeStatus {
  at: number; version: string; uptimeSeconds: number
  config: { packetsPerSecond: number; inboundPerSecond: number; inboundPerSourcePerSecond: number; queriesPerSourcePerMinute: number; fetchConcurrency: number; crawlWorkers: number }
  table: { size: number; bucketCapacity: number; buckets: { prefix: number; count: number }[] }
  rates: { packetsOutPerSecond: number; packetsInPerSecond: number; queriesPerSecond: number; responseRate: number }
  dropped: { windowMinutes: number; inboundLimited: number; inboundLimitedPerSource: number; inboundLimitedGlobal: number; malformedReplies: number; metadataDialsRefused: number }
  queues: { frontier: number; fetchQueue: number; fetchWaitP50Seconds: number; gated: number; sightings: number; goroutines: number }
}
