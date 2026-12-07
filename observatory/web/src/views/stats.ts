import {
  ApiError, getArchive, getBoards, getDistributions, getEcosystem, getHistory, getInsights, getKeyspace,
  getRecent, getReferrals, getSeries, getSnapshotTimes, getTop, search as searchAPI,
} from '../api'
import {
  archiveLines, archiveTable, bar, barTable, clientEcoTable, complianceTable, deltaTable, heatmap, heatTable,
  hist, histTable, hostingChurnBars, hostingMatrix, latencyCurve, latencyCurveTable, lifetimeBars, lifetimeTable,
  lines, linesTable, referralMap, sourceComparison, stacked, swarmHealthBars, swarmHealthTable, swarmScatter,
  swarmScatterTable, treemap, treemapTable, worldMap,
} from '../charts/charts'
import { archiveCalendar } from '../charts/calendar'
import { downloadCSV, downloadFigurePNG, primaryFigureSVG } from '../charts/export'
import { solarCaption } from '../charts/solar'
import { categoryRows, clientShareRows, dayNight, risingWords, snapshotIndex } from '../charts/insight'
import { columnWidth, restartTimes, seriesRows, sumSeries } from '../charts/shape'
import { h } from '../dom'
import { creditNodes } from '../credit'
import { SWARM_UNKNOWN, ago, bytes, count, pct, plural, swarmUnknown } from '../format'
import { copyButton, linkTo, openDetail } from '../hud/detail'
import { CATEGORIES, glyph } from '../hud/feed'
import { helpLink } from '../help'
import { siteLinks } from '../links'
import { statsHash, type Range, type Route, type StatsSection } from '../lenses/route'
import { summarizeWeather } from '../lenses/weather'
import type { Lens } from '../lenses/types'
import { getSettings } from '../settings'
import { renderDispatch } from './digest'
import { mountTimelapse } from './timelapse'
import type {
  Archive, Bucket, Complaint, Ecosystem, History, Insights, Keyspace, Leaderboards, Referrals, Series, Snapshot, Torrent,
} from '../types'

type Section = StatsSection | 'search'

// Loaded is what one tab fetched; the view keeps the latest to redraw from.
type Loaded =
  | { kind: 'search'; query: string; category: string; ext?: string; minSize?: number; maxSize?: number; scraped?: boolean; res: Torrent[] }
  | { kind: 'network'; snap: Snapshot; s: Series[]; earlier?: Snapshot; keyspace?: Keyspace }
  | { kind: 'protocol'; s: Series[]; eco?: Ecosystem; referrals?: Referrals; keyspace?: Keyspace; insights?: Insights }
  | { kind: 'torrents'; snap: Snapshot; earlier?: Snapshot; s: Series[]; recent: Torrent[]; top: Torrent[]; insights?: Insights }
  | { kind: 'trends'; insights?: Insights; history?: History; latest: Snapshot; earlier?: Snapshot; archive: Archive; archiveDays: ArchiveWindow }
  | { kind: 'boards'; window: BoardWindow; boards: Leaderboards }
  | { kind: 'crawler'; s: Series[] }

type ArchiveWindow = 30 | 90 | 365
const ARCHIVE_WINDOWS: { days: ArchiveWindow; label: string }[] = [
  { days: 30, label: '30d' },
  { days: 90, label: '90d' },
  { days: 365, label: '1y' },
]

type BoardWindow = '1h' | '24h' | '48h'
const BOARD_WINDOWS: BoardWindow[] = ['1h', '24h', '48h']
const NODE_LIFETIME_BUCKETS = ['<5m', '5-30m', '30m-2h', '2-6h', '6-24h', '>24h']

// TOPICS names the glossary entry each figure's "?" opens.
const TOPICS: Record<string, string> = {
  'Where the network lives': 'map', 'Top countries': 'countries', 'Who carries it': 'networks', 'What it runs': 'clients',
  'BEP 51 support': 'bep-51', 'Bytes by category and file type': 'treemap',
  'How long torrents stay active': 'lifecycle', 'New torrents per hour': 'trends', 'Rising words': 'trends',
  'Trending words': 'trends', 'Title scripts': 'trends', 'Client share over time': 'clients', 'Follow the sun': 'daynight',
  'Macro archive': 'archive', 'Biggest swarms': 'boards', 'Biggest new torrents': 'boards', 'Most reported': 'boards',
  'Found by source': 'bep-51', 'Fetch outcomes': 'bep-9', 'How popular': 'bep-33',
  'Swarm health': 'bep-33', 'Size vs swarm': 'bep-33', 'Discovery sources': 'bep-51',
  'Inbound vs outbound queries': 'protocol', 'BEP 42 and BEP 51 compliance': 'bep-42',
  'Client ecosystem': 'protocol', 'Cross-border referral flows': 'referrals', 'Keyspace uniformity': 'keyspace',
  'Hosting vs residential lifetime': 'protocol', 'XOR distance vs latency': 'protocol',
}

function figure(title: string, caption: string, ...content: (Node | null)[]) {
  const topic = TOPICS[title]
  const fig = h('figure', { class: 'figure' }, h('h3', {}, title), topic ? helpLink(topic, title) : null, ...content, h('figcaption', {}, caption))
  if (primaryFigureSVG(fig)) {
    const slug = title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'chart'
    const btn = h('button', { type: 'button', class: 'btn-inline fig-export', 'aria-label': `Download ${title} as PNG` }, '⤓ PNG')
    btn.addEventListener('click', () => { void downloadFigurePNG(fig, `${slug}.png`) })
    fig.insertBefore(btn, fig.firstElementChild?.nextSibling ?? null)
  }
  return fig
}

// networkHref links an AS bar to that network's panel; the "other" roll-up has none.
const networkHref = (key: string) => (/^AS\d+$/.test(key) ? `#as=${key}` : undefined)
const countryHref = (key: string) => (/^[A-Z]{2}$/i.test(key) && key.toUpperCase() !== 'XX' ? `#country=${key.toUpperCase()}` : undefined)

// complaintList shows what visitors flagged as counts only: a category, how
// many reports and why. No title, infohash or size is ever shown here.
function complaintList(cs: Complaint[]) {
  if (!cs.length) return h('p', { class: 'label' }, 'nothing reported in this window')
  return h('ol', { class: 'tlist complaints' }, ...cs.map(c => h('li', {},
    h('span', { 'aria-hidden': 'true' }, glyph[c.category] ?? '○'), h('span', { class: 'name' }, `${plural(c.count, 'report')} · ${c.category}`),
    h('span', { class: 'meta' }, `reported as ${c.reasons.join(' and ') || 'other'}`))))
}

// wide is a figure spanning the whole grid row.
function wide(title: string, caption: string, ...content: (Node | null)[]) {
  const f = figure(title, caption, ...content)
  f.classList.add('wide')
  return f
}

// torrentList renders torrents as text. Names are untrusted (and already
// replaced by the server for adult titles); they only become text nodes.
function torrentList(ts: Torrent[]) {
  if (!ts.length) return h('p', { class: 'label' }, 'nothing here yet')
  return h('ol', { class: 'tlist' },
    ...ts.map(t => {
      const swarm = swarmUnknown(t)
      const btn = h('button', { type: 'button', 'data-ih': t.infohash },
        h('span', { 'aria-hidden': 'true' }, glyph[t.category] ?? '○'), h('span', { class: 'name' }, t.name), h('span', { class: 'num' }, bytes(t.size)),
        h('span', { class: 'meta' }, `${t.category} · ${plural(t.files, 'file')} · `,
          swarm ? h('span', { title: SWARM_UNKNOWN }, '— seeders') : plural(t.seeders, 'seeder'), ` · first seen ${ago(t.firstSeen)}`))
      btn.addEventListener('click', () => { void openDetail(t.infohash) })
      return h('li', { class: t.masked ? 'masked' : undefined }, btn)
    }))
}

// The server returns at most this many search results by default.
const SEARCH_LIMIT = 50

type SortKey = 'relevance' | 'seeders' | 'size' | 'newest'
const SORTS: SortKey[] = ['relevance', 'seeders', 'size', 'newest']
// sortResults orders search results; relevance is the server's order.
function sortResults(ts: Torrent[], by: SortKey): Torrent[] {
  if (by === 'relevance') return ts
  // Unknown swarms sort below every known one.
  const key = (t: Torrent) => (by === 'seeders' ? (swarmUnknown(t) ? -1 : t.seeders) : by === 'size' ? t.size : t.firstSeen)
  return [...ts].sort((a, b) => key(b) - key(a))
}

const pick = (series: Series[], names: string[]) => series.filter(s => names.includes(s.metric))

// LABELS names every plotted metric for readers; charts never show a raw
// metric key.
const LABELS: Record<string, string> = {
  nodes_alive: 'alive', nodes_seen_48h: 'seen (48h)', nodes_new: 'new / min', response_rate: 'response rate',
  latency_p50: 'p50', latency_p90: 'p90', latency_p99: 'p99', bep51_pct: 'BEP 51 share',
  'infohashes.sample': 'sampled from nodes', 'infohashes.get_peers': 'seen in peer lookups', 'infohashes.announce': 'announced to us',
  metadata_fetched: 'fetched', metadata_failed: 'failed', lookups_empty: 'no node answered',
  'metadata_failed.no_peers': 'no peers', 'metadata_failed.timeout': 'timed out', 'metadata_failed.refused': 'refused',
  'metadata_failed.invalid': 'invalid', 'metadata_failed.blocked': 'blocked',
  'queries_sent.sample_infohashes': 'sample infohashes', 'queries_sent.find_node': 'find node', 'queries_sent.get_peers': 'get peers', 'queries_sent.ping': 'ping',
  bytes_in: 'in', bytes_out: 'out', packets_in: 'in', packets_out: 'out', cpu_pct: 'CPU',
  frontier: 'nodes to query', pipeline_queue: 'hashes to fetch', pipeline_wait_p50: 'wait p50 (s)', pipeline_stale: 'discarded / min',
  pipeline_dropped: 'pipeline drops (total)', pipeline_gated: 'gated fetches (total)', bus_dropped: 'event-bus drops',
  queries_limited: 'rate-limited queries', frontier_evicted: 'evicted from frontier', frontier_refused: 'refused by frontier',
  pipeline_touch_dropped: 'last-seen updates lost',
}
// rows picks metrics and labels them for a chart.
const rows = (series: Series[], names: string[]) => seriesRows(pick(series, names), LABELS)

const PROTOCOL_LABELS: Record<string, string> = {
  bep42_pct: 'BEP 42 IP-compliant',
  bep51_pct: 'BEP 51 indexing',
  'queries_sent.ping': 'out · ping',
  'queries_sent.find_node': 'out · find node',
  'queries_sent.get_peers': 'out · get peers',
  'queries_sent.sample_infohashes': 'out · sample infohashes',
  'queries_sent.announce_peer': 'out · announce peer',
  'queries_received.ping': 'in · ping',
  'queries_received.find_node': 'in · find node',
  'queries_received.get_peers': 'in · get peers',
  'queries_received.sample_infohashes': 'in · sample infohashes',
  'queries_received.announce_peer': 'in · announce peer',
}

const NETWORK = ['nodes_alive', 'nodes_seen_48h', 'nodes_new', 'response_rate', 'latency_p50', 'latency_p90', 'latency_p99', 'bep51_pct']
const PROTOCOL_QUERY_METRICS = [
  'queries_sent.ping', 'queries_sent.find_node', 'queries_sent.get_peers', 'queries_sent.sample_infohashes', 'queries_sent.announce_peer',
  'queries_received.ping', 'queries_received.find_node', 'queries_received.get_peers', 'queries_received.sample_infohashes', 'queries_received.announce_peer',
]
const PROTOCOL_METRICS = ['bep42_pct', 'bep51_pct', ...PROTOCOL_QUERY_METRICS, 'uptime_s']
const FOUND = ['infohashes.sample', 'infohashes.get_peers', 'infohashes.announce']
const FAILED = ['metadata_failed.no_peers', 'metadata_failed.timeout', 'metadata_failed.refused', 'metadata_failed.invalid', 'metadata_failed.blocked']
const FUNNEL = [...FOUND, 'metadata_fetched', 'lookups_empty', ...FAILED]
const TRAFFIC = ['queries_sent.sample_infohashes', 'queries_sent.find_node', 'queries_sent.get_peers', 'queries_sent.ping',
  'bytes_in', 'bytes_out', 'packets_in', 'packets_out']
const BOX = ['cpu_pct', 'rss_bytes', 'db_bytes', 'goroutines', 'frontier', 'pipeline_queue', 'pipeline_dropped', 'pipeline_gated', 'bus_dropped', 'queries_limited', 'frontier_evicted', 'frontier_refused', 'pipeline_wait_p50', 'pipeline_stale', 'pipeline_touch_dropped']

// mountStats builds the Stats view: every metric group as charts, plus search
// results. It is a view like the ring and the graph: mounting starts its
// one-minute refresh and destroying it stops everything.
//
// The tab, range and search live in the URL (see lenses/route.ts): the view
// starts from opts, reports each change the reader makes through
// onNavigate (tab and search changes as new history entries, range changes
// in place), and follows the URL on Back and Forward through apply().
export type StatsView = Lens & { search(q: string): void; apply(r: Route): void; hash(): string }
// focus (default true) moves keyboard focus to the view's heading; it is off
// for the view a visit lands on, so Tab starts at the top bar (#29).
export function mountStats(root: HTMLElement, opts: {
  section?: StatsSection; range?: Range; at?: number; query?: string; category?: string
  ext?: string; minSize?: number; maxSize?: number; scraped?: boolean; focus?: boolean
  onNavigate?: (hash: string, mode: 'push' | 'replace') => void
} = {}): StatsView {
  const body = h('div', { class: 'grid' })
  let lastQuery = opts.query ?? ''
  let lastCategory = opts.category ?? ''
  let lastExt = opts.ext ?? ''
  let lastMinSize = opts.minSize ?? 0
  let lastMaxSize = opts.maxSize ?? 0
  let lastScraped = opts.scraped ?? false
  const hasSearch = () => Boolean(lastQuery || lastCategory || lastExt || lastMinSize > 0 || lastMaxSize > 0 || lastScraped)
  let section: Section = hasSearch() ? 'search' : (opts.section ?? 'network')
  let range: Range = opts.range ?? '48h'
  // at is the snapshot time the timelapse shows (undefined: the latest).
  let at: number | undefined = opts.at
  // snapTimes are the stored snapshot times, oldest first.
  let snapTimes: number[] = []
  let boardWindow: BoardWindow = '24h'
  let archiveDays: ArchiveWindow = 30
  let diffMode = false
  // Where ✕ on the results tab returns to.
  let previous: StatsSection = opts.section ?? 'network'
  let seq = 0
  // How search results are ordered; a reader's choice, kept across searches.
  let sortBy: SortKey = 'relevance'
  // The timelapse scrubs the snapshot figures, which only these tabs have.
  const hasSnapshots = (sec: Section) => sec === 'network' || sec === 'torrents'
  const hash = () => section === 'search'
    ? statsHash({
        query: lastQuery, category: lastCategory, ext: lastExt || undefined,
        minSize: lastMinSize || undefined, maxSize: lastMaxSize || undefined, scraped: lastScraped || undefined,
      })
    : statsHash({ section, range, at: hasSnapshots(section) ? at : undefined })
  const navigate = (mode: 'push' | 'replace') => opts.onNavigate?.(hash(), mode)
  const tabButtons = new Map<Section, HTMLButtonElement>()
  const tab = (s: StatsSection, label: string) => {
    const b = h('button', { 'aria-pressed': String(s === section) }, label)
    b.addEventListener('click', () => { section = s; navigate('push'); void load() })
    tabButtons.set(s, b)
    return b
  }
  const rangeSel = h('select', { 'aria-label': 'time range' }, ...['1h', '6h', '24h', '48h'].map(r => h('option', { value: r, selected: r === range }, r)))
  rangeSel.addEventListener('change', () => { range = rangeSel.value as Range; navigate('replace'); void load() })
  const heading = h('h2', { tabindex: -1 }, 'Statistics')
  // When the figures were last fetched, so a reader knows how fresh they are.
  const stamp = h('span', { class: 'label updated' })
  // Search results get a tab only while there is a query or filter: named
  // after it, replaced by the next search and closed with ✕. The query is
  // untrusted text and only ever becomes a text node.
  const resultsSlot = h('span', { class: 'results-tab' })
  const renderResultsTab = () => {
    if (!hasSearch()) { resultsSlot.replaceChildren(); tabButtons.delete('search'); return }
    const label = lastQuery ? `“${lastQuery}”` : 'Filtered'
    const b = h('button', { 'aria-pressed': String(section === 'search'), title: lastQuery || 'Filtered torrents' }, label)
    b.addEventListener('click', () => { section = 'search'; navigate('push'); void load() })
    const close = h('button', { class: 'close', 'aria-label': 'Close search results', title: 'close search results' }, '✕')
    close.addEventListener('click', () => {
      lastQuery = ''
      lastCategory = ''
      lastExt = ''
      lastMinSize = 0
      lastMaxSize = 0
      lastScraped = false
      section = previous
      renderResultsTab()
      navigate('push')
      void load()
    })
    tabButtons.set('search', b)
    resultsSlot.replaceChildren(b, close)
  }
  renderResultsTab()
  // Scrubbing redraws the snapshot figures at the chosen time; the series
  // already fetched are kept (see load's scrub option).
  const reducedMotion = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches
  const timelapse = mountTimelapse({ reduced: reducedMotion, onAt: a => { at = a; navigate('replace'); void load({ background: true, scrub: true }) } })
  const diffBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-pressed': 'false' }, 'Compare vs 24h ago')
  diffBtn.disabled = true
  diffBtn.addEventListener('click', () => {
    diffMode = !diffMode
    diffBtn.setAttribute('aria-pressed', String(diffMode))
    render()
  })
  const statsTools = h('div', { class: 'stats-tools' }, timelapse.el, diffBtn)
  const view = h('section', { class: 'stats-view', 'aria-label': 'Statistics' },
    h('div', { class: 'stats-top' },
      h('div', { class: 'stats-head' }, heading, tab('network', 'Network'), tab('protocol', 'Protocol'), tab('torrents', 'Torrents'), tab('trends', 'Trends'), tab('boards', 'Boards'), tab('crawler', 'Crawler'), resultsSlot, rangeSel, stamp),
      statsTools),
    body,
    h('p', { class: 'stats-links label' }, ...siteLinks()),
    h('div', { class: 'stats-credit' }, ...creditNodes()))
  root.append(view)
  // Charts read theme colours when built, so redraw them on a theme switch,
  // from the data already fetched.
  let rerenderPending = false
  const onTheme = () => {
    if (section === 'search' || rerenderPending) return
    rerenderPending = true
    queueMicrotask(() => { rerenderPending = false; render() })
  }
  window.addEventListener('themechange', onTheme)
  window.addEventListener('settingschange', onTheme)

  // cache holds the last data fetched for the view on screen, so a theme
  // switch (or a resize) redraws without refetching.
  let cache: Loaded | undefined
  let fetchedAt = 0

  // snapshots already fetched, by their stored time, so replaying the
  // timelapse never asks twice (the per-visitor limit is 2 requests a second).
  const snaps = new Map<number, Snapshot>()
  async function snapshotAt(when: number | undefined, signal: AbortSignal): Promise<Snapshot> {
    if (when === undefined) return getDistributions(signal)
    const hit = snaps.get(when)
    if (hit) return hit
    const snap = await getDistributions(signal, when)
    if (snaps.size >= 64) snaps.delete(snaps.keys().next().value as number)
    snaps.set(when, snap)
    return snap
  }
  // loadTimes keeps the list of snapshot times fresh and tells the timelapse.
  async function loadTimes(signal: AbortSignal) {
    try {
      snapTimes = (await getSnapshotTimes(signal)).times ?? []
    } catch { return }
    // A time from a link may fall between snapshots: show the stored one.
    if (at !== undefined && snapTimes.length) {
      const i = snapshotIndex(snapTimes, at)
      const exact = i >= snapTimes.length - 1 ? undefined : snapTimes[i]
      if (exact !== at) { at = exact; navigate('replace') }
    }
    timelapse.setTimes(snapTimes, at)
  }

  async function loadEarlier(latestAt: number | undefined, signal: AbortSignal): Promise<Snapshot | undefined> {
    if (!latestAt) return undefined
    try {
      const times = snapTimes.length ? snapTimes : (await getSnapshotTimes(signal)).times ?? []
      const t = times[snapshotIndex(times, latestAt - 24 * 3600)]
      if (t !== undefined && latestAt - t >= 6 * 3600) return await snapshotAt(t, signal)
    } catch { /* need more history */ }
    return undefined
  }

  // fetchSection gets everything one tab needs. reuse is what the tab already
  // showed: a scrub (moving the timelapse) fetches only the new snapshot.
  async function fetchSection(sec: Section, rng: string, signal: AbortSignal, reuse?: Loaded): Promise<Loaded> {
    if (sec === 'search') {
      const hasExtra = Boolean(lastExt || lastMinSize > 0 || lastMaxSize > 0 || lastScraped)
      const res = (lastQuery || lastCategory || hasExtra)
        ? await searchAPI(
            lastQuery,
            hasExtra
              ? { category: lastCategory, ext: lastExt || undefined, minSize: lastMinSize || undefined, maxSize: lastMaxSize || undefined, scraped: lastScraped || undefined }
              : lastCategory,
            signal,
          )
        : []
      return {
        kind: 'search', query: lastQuery, category: lastCategory,
        ext: lastExt || undefined, minSize: lastMinSize || undefined, maxSize: lastMaxSize || undefined, scraped: lastScraped || undefined,
        res,
      }
    }
    if (sec === 'crawler') {
      // /api/series/batch takes at most 16 metrics, so traffic and box go separately.
      const [traffic, box] = await Promise.all([getSeries(TRAFFIC, rng, signal), getSeries([...BOX, 'uptime_s'], rng, signal)])
      return { kind: 'crawler', s: [...traffic, ...box] }
    }
    if (sec === 'protocol') {
      const [s, eco, referrals, keyspace, insights] = await Promise.all([
        getSeries(PROTOCOL_METRICS, rng, signal),
        getEcosystem(signal).catch(() => undefined),
        getReferrals(signal).catch(() => undefined),
        getKeyspace(signal).catch(() => undefined),
        getInsights(signal).catch(() => undefined),
      ])
      return { kind: 'protocol', s, eco, referrals, keyspace, insights }
    }
    if (sec === 'trends') {
      const [insights, history, latest, archive] = await Promise.all([
        getInsights(signal).catch(() => undefined),
        getHistory(signal).catch(() => undefined),
        getDistributions(signal),
        getArchive(archiveDays, signal).catch((): Archive => ({ days: archiveDays, rollups: [] })),
      ])
      // About a day earlier, for the words that are rising.
      const earlier = await loadEarlier(latest.at, signal)
      return { kind: 'trends', insights, history, latest, earlier, archive, archiveDays }
    }
    if (sec === 'boards') return { kind: 'boards', window: boardWindow, boards: await getBoards(boardWindow, signal) }
    const snap: Snapshot = await snapshotAt(at, signal)
    if (sec === 'network') {
      const [s, earlier, keyspace] = await Promise.all([
        reuse?.kind === 'network' ? Promise.resolve(reuse.s) : getSeries([...NETWORK, 'uptime_s'], rng, signal),
        at === undefined ? (reuse?.kind === 'network' && reuse.earlier ? Promise.resolve(reuse.earlier) : loadEarlier(snap.at, signal)) : Promise.resolve(undefined),
        reuse?.kind === 'network' && reuse.keyspace ? Promise.resolve(reuse.keyspace) : getKeyspace(signal).catch(() => undefined),
      ])
      return { kind: 'network', snap, s, earlier, keyspace }
    }
    if (reuse?.kind === 'torrents') return { ...reuse, snap, earlier: at === undefined ? reuse.earlier : undefined }
    const [s, recent, top, insights, earlier] = await Promise.all([
      getSeries([...FUNNEL, 'uptime_s'], rng, signal),
      getRecent(30, '', signal),
      getTop(20, signal),
      getInsights(signal).catch(() => undefined),
      at === undefined ? loadEarlier(snap.at, signal) : Promise.resolve(undefined),
    ])
    return { kind: 'torrents', snap, earlier, s, recent, top, insights }
  }

  // build turns fetched data into figures, off-DOM. Charts are drawn at the
  // width of the grid column they land in, so text is never scaled down.
  // drawnAt is the chart widths of what is on screen ("full:column").
  let drawnAt = ''
  const widths = () => {
    const full = Math.max(280, body.clientWidth)
    const width = Math.max(280, columnWidth(body.clientWidth))
    return { full, width, key: `${full}:${width}` }
  }
  function build(d: Loaded): Node[] {
    const { full, width, key } = widths()
    drawnAt = key
    if (d.kind === 'search') {
      const q = d.query
      const sorted = sortResults(d.res, sortBy)
      const n = sorted.length
      const hasAny = Boolean(q || d.category || d.ext || d.minSize || d.maxSize || d.scraped)
      const csvBtn = h('button', { type: 'button', class: 'btn-inline' }, '⤓ CSV')
      csvBtn.addEventListener('click', () => {
        downloadCSV('search-results.csv',
          ['name', 'category', 'size_bytes', 'files', 'seeders', 'leechers', 'infohash'],
          sorted.map(t => [
            t.name, t.category, String(t.size), String(t.files),
            swarmUnknown(t) ? '' : String(t.seeders), swarmUnknown(t) ? '' : String(t.leechers), t.infohash,
          ]))
      })
      const sorts = h('p', { class: 'label sort', role: 'group', 'aria-label': 'Sort results' }, 'sort: ',
        ...SORTS.map(k => {
          const b = h('button', { 'aria-pressed': String(k === sortBy), 'data-sort': k }, k)
          b.addEventListener('click', () => {
            sortBy = k
            render()
            body.querySelector<HTMLElement>(`.sort [data-sort="${k}"]`)?.focus({ preventScroll: true })
          })
          return b
        }),
        hasAny ? ' · ' : null,
        hasAny ? copyButton('copy link', () => linkTo(statsHash({ query: q, category: d.category, ext: d.ext, minSize: d.minSize, maxSize: d.maxSize, scraped: d.scraped }))) : null,
        n ? ' · ' : null,
        n ? csvBtn : null)
      const cats = h('p', { class: 'label cats', role: 'group', 'aria-label': 'Filter results by category' }, 'category: ',
        // The API refuses category=adult for search, so it is not offered here.
        ...['', ...CATEGORIES.filter(c => c !== 'adult')].map(c => {
          const b = h('button', { 'aria-pressed': String(c === d.category), 'data-cat': c }, c === '' ? 'all' : c)
          b.addEventListener('click', () => {
            lastCategory = c
            renderResultsTab()
            navigate('push')
            void load().then(() => body.querySelector<HTMLElement>(`[data-cat="${c}"]`)?.focus({ preventScroll: true }))
          })
          return b
        }))
      const extInput = h('input', { type: 'text', placeholder: 'ext (e.g. mkv)', value: d.ext ?? '', 'aria-label': 'Filter by file extension' }) as HTMLInputElement
      const minOpts: [string, string][] = [
        ['', 'Any min size'],
        [String(10 * 1024 * 1024), '≥ 10 MB'],
        [String(100 * 1024 * 1024), '≥ 100 MB'],
        [String(1024 ** 3), '≥ 1 GB'],
        [String(10 * 1024 ** 3), '≥ 10 GB'],
      ]
      const maxOpts: [string, string][] = [
        ['', 'Any max size'],
        [String(100 * 1024 * 1024), '≤ 100 MB'],
        [String(1024 ** 3), '≤ 1 GB'],
        [String(10 * 1024 ** 3), '≤ 10 GB'],
        [String(100 * 1024 ** 3), '≤ 100 GB'],
      ]
      const curMin = d.minSize ? String(d.minSize) : ''
      const curMax = d.maxSize ? String(d.maxSize) : ''
      const minSel = h('select', { 'aria-label': 'Minimum size' }, ...minOpts.map(([v, lbl]) => h('option', { value: v, selected: v === curMin }, lbl))) as HTMLSelectElement
      const maxSel = h('select', { 'aria-label': 'Maximum size' }, ...maxOpts.map(([v, lbl]) => h('option', { value: v, selected: v === curMax }, lbl))) as HTMLSelectElement
      const scrapedCb = h('input', { type: 'checkbox' }) as HTMLInputElement
      scrapedCb.checked = Boolean(d.scraped)
      const applyBtn = h('button', { type: 'submit', class: 'btn-inline' }, 'Apply')
      const hasFilters = Boolean(d.category || d.ext || d.minSize || d.maxSize || d.scraped)
      const clearBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Clear filters')
      const filtersForm = h('form', { class: 'search-filters', 'aria-label': 'Advanced search filters' },
        extInput, minSel, maxSel, h('label', {}, scrapedCb, ' scraped only'), applyBtn, hasFilters ? clearBtn : null)
      filtersForm.addEventListener('submit', e => {
        e.preventDefault()
        const clean = extInput.value.trim().replace(/^\./, '').toLowerCase()
        lastExt = /^[a-z0-9]{1,10}$/.test(clean) ? clean : ''
        lastMinSize = minSel.value ? Number(minSel.value) : 0
        lastMaxSize = maxSel.value ? Number(maxSel.value) : 0
        if (lastMinSize > 0 && lastMaxSize > 0 && lastMinSize > lastMaxSize) lastMaxSize = 0
        lastScraped = scrapedCb.checked
        renderResultsTab()
        navigate('push')
        void load()
      })
      clearBtn.addEventListener('click', () => {
        lastCategory = ''
        lastExt = ''
        lastMinSize = 0
        lastMaxSize = 0
        lastScraped = false
        if (!lastQuery) section = previous
        renderResultsTab()
        navigate('push')
        void load()
      })
      const caption = n >= SEARCH_LIMIT
        ? `Showing the first ${SEARCH_LIMIT} matches in the 48-hour window; a narrower search finds the rest. Adult titles are hidden.`
        : `${plural(n, 'match', 'matches')} in the 48-hour window. Adult titles are hidden.`
      const headingText = q ? `Search: “${q}”` : hasAny ? 'Filtered torrents' : 'Search'
      return [wide(headingText, caption, hasAny ? cats : null, hasAny ? filtersForm : null, n ? sorts : null, torrentList(sorted))]
    }
    if (d.kind === 'trends') {
      const out: Node[] = []
      const ins = d.insights
      if (ins?.hours?.length) {
        const hourRows = categoryRows(ins.hours, ins.at)
        out.push(wide('New torrents per hour', 'Torrents first seen in each complete hour, by category (adult is counted in the Torrents tab but not charted here). Gaps are hours the crawler was down.',
          stacked(hourRows, { width: full, title: 'New torrents per hour' }), linesTable(hourRows)))
      }
      const rising = risingWords(d.latest.words, d.earlier?.words, 15)
      const wordRows = rising.map(r => ({ key: r.word, count: Math.round(r.delta * 1000) }))
      out.push(figure('Rising words', d.earlier
        ? 'Words whose share of the trending list grew most since the snapshot about a day earlier (per mille points). Adult and hidden titles are excluded.'
        : 'Needs about six hours of snapshots to compare; check back soon.',
      bar(wordRows, { width, n: 15, title: 'Rising words' }), barTable(wordRows, 15)))
      const pts = d.history?.points ?? []
      if (pts.length) {
        const clients = clientShareRows(pts)
        out.push(figure('Client share over time', 'Each client’s share of alive nodes, sampled about every half hour from the stored snapshots.',
          stacked(clients, { width, title: 'Client share over time', percent: true }), linesTable(clients, { percent: true })))
        const dn = dayNight(pts)
        out.push(wide('Follow the sun', `Alive nodes by UTC hour of day for the busiest countries, averaged over ${plural(dn.samples, 'snapshot')}; each country is shaded against its own busiest hour, so the bright band follows the sun.`,
          heatmap(dn, { width: full, title: 'Follow the sun' }), heatTable(dn)))
      }
      const archToggle = h('p', { class: 'label sort', role: 'group', 'aria-label': 'Archive window' }, 'window: ', ...ARCHIVE_WINDOWS.map(w => {
        const b = h('button', { 'aria-pressed': String(w.days === d.archiveDays), 'data-archive': String(w.days) }, w.label)
        b.addEventListener('click', () => {
          archiveDays = w.days
          void load().then(() => body.querySelector<HTMLElement>(`[data-archive="${w.days}"]`)?.focus({ preventScroll: true }))
        })
        return b
      }))
      const rollups = d.archive.rollups ?? []
      out.push(wide('Macro archive',
        `Daily rollups kept after 48-hour torrents and raw 5-minute snapshots prune (${d.archiveDays}d window, ${plural(rollups.length, 'day')} recorded).`,
        archToggle,
        archiveCalendar(rollups),
        archiveLines(rollups, { width: full, title: 'Macro archive' }),
        archiveTable(rollups)))
      return out
    }
    if (d.kind === 'boards') {
      const toggle = h('p', { class: 'label sort', role: 'group', 'aria-label': 'Time window' }, 'window: ', ...BOARD_WINDOWS.map(w => {
        const b = h('button', { 'aria-pressed': String(w === d.window), 'data-window': w }, w)
        b.addEventListener('click', () => {
          boardWindow = w
          void load().then(() => body.querySelector<HTMLElement>(`[data-window="${w}"]`)?.focus({ preventScroll: true }))
        })
        return b
      }))
      const b = d.boards
      return [
        wide('Leaderboards', `Torrents seen in the last ${d.window === '1h' ? 'hour' : d.window}. Adult and hidden torrents are left out.`, toggle),
        figure('Biggest swarms', 'Largest swarms among torrents we scraped (a swarm we could not scrape is not ranked), last seen in the window.', torrentList(b.swarms ?? [])),
        figure('Biggest new torrents', 'The largest torrents first seen in the window.', torrentList(b.large ?? [])),
        figure('Most reported', 'Torrents visitors flagged in the window, as counts only: no title, hash or size is shown, and a report is an allegation, not a finding.', complaintList(b.complaints ?? [])),
      ]
    }
    const s = d.s
    const restarts = restartTimes(s.find(x => x.metric === 'uptime_s'))
    // Each chart is named by its figure title and followed by its data as a
    // table, so its values never need a hover.
    type Rows = ReturnType<typeof rows>
    const lineFig = (title: string, caption: string, r: Rows, o: { percent?: boolean; y?: 'symlog'; wide?: boolean } = {}) =>
      (o.wide ? wide : figure)(title, caption, lines(r, { width: o.wide ? full : width, restarts, percent: o.percent, y: o.y, title }), linesTable(r, { percent: o.percent }))
    const barFig = (title: string, caption: string, b: Bucket[] | undefined, n = 15, href?: (key: string) => string | undefined, extra?: Node | null) =>
      figure(title, caption, bar(b, { width, n, title, href }), extra ?? null, barTable(b, n, href))
    const histFig = (title: string, caption: string, b: Bucket[] | undefined) =>
      figure(title, caption, hist(b, { width, title }), histTable(b))
    if (d.kind === 'network') {
      const snap = d.snap
      const host = snap.hosting ?? []
      const ht = host.reduce((a, b) => a + b.count, 0) || 1
      const mapTitle = 'Where the network lives'
      const prev = diffMode && at === undefined ? d.earlier : undefined
      const showSolar = getSettings().terminator
      const solarAt = snap.at || Math.floor(Date.now() / 1000)
      return [
        renderDispatch({ snap, earlier: d.earlier, series: s, keyspace: d.keyspace }),
        lineFig('Nodes over time', 'Alive = answered or queried us in the last 15 minutes. Seen = any contact in 48 h.', rows(s, ['nodes_alive', 'nodes_seen_48h', 'nodes_new']), { wide: true }),
        wide(mapTitle, `Alive nodes by country, with cities as dots. Select a country for details. Geolocation by DB-IP; no addresses are published.${showSolar ? ` ${solarCaption(solarAt)}` : ''}`, worldMap(snap.countries, snap.cities, { width: full, title: mapTitle, terminatorAt: showSolar ? solarAt : undefined }), barTable(snap.countries, 20, countryHref)),
        barFig('Top countries', 'Share of alive nodes. Select a country for details.', snap.countries, 15, countryHref, prev ? deltaTable(snap.countries, prev.countries, 15, countryHref) : null),
        barFig('Who carries it', `Networks (autonomous systems). ${host.map(b => `${b.label || b.key} ${pct(b.count / ht)}`).join(' · ')}. Select a network for its countries and client mix.`, snap.asns, 15, networkHref, prev ? deltaTable(snap.asns, prev.asns, 15, networkHref) : null),
        barFig('What it runs', 'Client software, from the version tag nodes send (best effort).', snap.clients, 15, undefined, prev ? deltaTable(snap.clients, prev.clients, 15) : null),
        lineFig('How healthy it is: response rate', 'Share of our queries that got an answer.', rows(s, ['response_rate']), { percent: true }),
        lineFig('Latency', 'Round-trip time of answered queries, per minute.', rows(s, ['latency_p50', 'latency_p90', 'latency_p99'])),
        histFig('Latency distribution', 'Last 5 minutes.', snap.latency),
        lineFig('BEP 51 support', 'Share of alive nodes that answer sample_infohashes.', rows(s, ['bep51_pct'])),
        histFig('Node lifetime', 'How long alive nodes have been around (since we first saw them).', snap.lifetime),
      ]
    }
    if (d.kind === 'protocol') {
      const queryMixRows = seriesRows(pick(s, PROTOCOL_QUERY_METRICS), PROTOCOL_LABELS)
      const bepRows = seriesRows(pick(s, ['bep42_pct', 'bep51_pct']), PROTOCOL_LABELS)
      const eco = d.eco
      const ref = d.referrals ?? { at: 0, windowSeconds: 300, total: 0, nodes: [], flows: [], hosting: [] }
      const hl = eco?.hostingLifetimes ?? { hosting: [], residential: [], unknown: [] }
      const hlRows = [
        { category: 'hosting', counts: hl.hosting ?? [], total: (hl.hosting ?? []).reduce((a, b) => a + b, 0) },
        { category: 'residential', counts: hl.residential ?? [], total: (hl.residential ?? []).reduce((a, b) => a + b, 0) },
        { category: 'unknown', counts: hl.unknown ?? [], total: (hl.unknown ?? []).reduce((a, b) => a + b, 0) },
      ]
      const ks = d.keyspace
      const prefixBuckets: Bucket[] = Array.from({ length: 16 }, (_, nib) => ({ key: `0x${nib.toString(16)}_`, count: 0 }))
      if (ks?.nodes?.length) {
        ks.nodes.forEach((v, i) => {
          const nib = Math.min(15, Math.floor((i * 16) / ks.nodes.length))
          const bucket = prefixBuckets[nib]
          if (bucket) bucket.count += v
        })
      }
      const weatherInfo = getSettings().weather ? summarizeWeather(ks) : undefined
      const ksSummary = ks
        ? h('p', { class: 'label' },
            `Uniformity skew ${ks.skewScore ?? 0}/100 · CV ${ks.cv !== undefined ? `${(ks.cv * 100).toFixed(1)}%` : '–'} · mean ${ks.mean !== undefined ? ks.mean.toFixed(1) : '–'}/slice`
            + (ks.hotSlices?.length ? ` · hot slices ${ks.hotSlices.slice(0, 6).join(', ')}` : '')
            + (weatherInfo && !weatherInfo.isUniform ? ` · ${weatherInfo.headline}` : ''))
        : h('p', { class: 'label' }, 'No keyspace uniformity samples yet.')
      return [
        wide('Inbound vs outbound queries', 'KRPC queries per minute sent by our crawler versus received from the DHT (log scale).',
          lines(queryMixRows, { width: full, restarts, y: 'symlog', title: 'Inbound vs outbound queries' }), linesTable(queryMixRows)),
        figure('BEP 42 and BEP 51 compliance', 'Share of alive nodes using BEP 42 IP-derived IDs and answering BEP 51 sample_infohashes, plus per-country breakdown (≥5 alive).',
          lines(bepRows, { width, restarts, title: 'BEP 42 and BEP 51 compliance' }), linesTable(bepRows), complianceTable(eco?.compliance ?? [])),
        wide('Client ecosystem',
          eco ? `BEP 42 ${eco.bep42Pct.toFixed(1)}% · BEP 51 ${eco.bep51Pct.toFixed(1)}% across ${count(eco.total)} alive nodes. Exotic clients require ≥5 alive nodes.` : 'Client protocol compliance and hosting split.',
          clientEcoTable(eco?.clients ?? [], eco?.exoticClients ?? [])),
        wide('Cross-border referral flows',
          `Node referrals across borders in the last ${Math.round(ref.windowSeconds / 60) || 5} minutes (flows ≥5 shown), plus hosting ↔ residential handoffs.`,
          referralMap(ref, { width: full, title: 'Cross-border referral flows' }), hostingMatrix(ref.hosting ?? [])),
        figure('Keyspace uniformity', 'Alive-node distribution grouped across the 16 top 4-bit XOR prefixes of the keyspace.',
          ksSummary, bar(prefixBuckets, { width, n: 16, title: 'Keyspace uniformity' }), barTable(prefixBuckets, 16)),
        figure('Hosting vs residential lifetime', 'Node age distribution comparing hosting ASNs against residential providers.',
          hostingChurnBars(hl, NODE_LIFETIME_BUCKETS, { width, title: 'Hosting vs residential lifetime' }), lifetimeTable(hlRows, NODE_LIFETIME_BUCKETS)),
        figure('XOR distance vs latency', 'Median (p50) and tail (p90) query RTT by shared XOR prefix bits with our crawler ID.',
          latencyCurve(eco?.prefixLatency ?? [], { width, title: 'XOR distance vs latency' }), latencyCurveTable(eco?.prefixLatency ?? [])),
        wide('Discovery sources', 'Comparison of torrents discovered by BEP 51 sampling, get_peers lookups, and announce_peer advertisements.',
          sourceComparison(d.insights?.sources ?? [], { width: full, title: 'Discovery sources' })),
      ]
    }
    if (d.kind === 'torrents') {
      const snap = d.snap
      const failed = rows(s, FAILED)
      const failTitle = 'Why fetches failed'
      const prev = diffMode && at === undefined ? d.earlier : undefined
      const sh = d.insights?.swarmHealth ?? []
      const sp = d.insights?.swarmPoints ?? []
      return [
        lineFig('Found by source', 'Infohashes found per minute: sampled from nodes (BEP 51), seen in peer lookups, and announced to us. Log scale: the sources differ by orders of magnitude.', rows(s, FOUND), { y: 'symlog', wide: true }),
        lineFig('Fetch outcomes', 'Per minute: metadata fetched, fetches that failed (all reasons), and peer lookups no node answered.', seriesRows([...pick(s, ['metadata_fetched']), sumSeries(pick(s, FAILED), 'metadata_failed'), ...pick(s, ['lookups_empty'])], LABELS)),
        figure(failTitle, 'Failed fetches per minute, stacked by reason.', stacked(failed, { width, title: failTitle }), linesTable(failed)),
        figure('What’s flowing', 'The newest torrents in the window.', torrentList(d.recent)),
        barFig('What it is', 'Torrents in the window by category.', snap.categories, 15, undefined, prev ? deltaTable(snap.categories, prev.categories, 15) : null),
        ...(d.insights && Array.isArray(d.insights.treemap) && Array.isArray(d.insights.lifetimes) ? [
          wide('Bytes by category and file type', 'What the torrents in the window would take to download (not what the site stores), by category and each torrent’s dominant file type. Adult is one tile, with no breakdown. Always the current window.',
            treemap(d.insights.treemap, { width: full, title: 'Bytes by category and file type' }), treemapTable(d.insights.treemap)),
          figure('How long torrents stay active', 'Time between the first and last time each torrent was seen, as a share of its category. Always the current window.',
            lifetimeBars(d.insights.lifetimes, d.insights.lifetimeBuckets ?? [], { width, title: 'How long torrents stay active' }), lifetimeTable(d.insights.lifetimes, d.insights.lifetimeBuckets ?? [])),
        ] : []),
        figure('Swarm health', 'Seeder-to-leecher health distribution by category across torrents in the 48-hour window.',
          swarmHealthBars(sh, { width, title: 'Swarm health' }), swarmHealthTable(sh)),
        figure('Size vs swarm', 'Sample of up to 400 scraped non-adult torrents comparing total payload size against estimated swarm size (log-log).',
          swarmScatter(sp, { width, title: 'Size vs swarm' }), swarmScatterTable(sp)),
        barFig('File types', 'Each torrent’s dominant file extension.', snap.extensions),
        histFig('Sizes', 'Total torrent size.', snap.sizes),
        histFig('File counts', 'Files per torrent.', snap.fileCounts),
        histFig('How popular', 'Swarm size (seeders + leechers), estimated from DHT scrapes.', snap.swarms),
        figure('Hottest right now', 'Largest swarms in the window.', torrentList(d.top)),
        ...(snap.scripts?.length ? [barFig('Title scripts', 'Dominant Unicode script in non-adult torrent titles over the last 48 hours.', snap.scripts)] : []),
        barFig('Trending words', 'Words rising in torrent names over the last 6 hours versus 48 hours. Adult titles excluded.', snap.words, 20),
      ]
    }
    const last = (m: string) => s.find(x => x.metric === m)?.points.at(-1)?.v ?? 0
    return [
      lineFig('Queries we send', 'Per minute, by KRPC method.', rows(s, ['queries_sent.sample_infohashes', 'queries_sent.find_node', 'queries_sent.get_peers', 'queries_sent.ping'])),
      lineFig('Bandwidth', 'Bytes per minute.', rows(s, ['bytes_in', 'bytes_out'])),
      lineFig('Packets', 'Packets per minute.', rows(s, ['packets_in', 'packets_out'])),
      lineFig('The box', `The machine the crawler runs on, now: CPU ${Math.round(last('cpu_pct'))}% · RAM ${bytes(last('rss_bytes'))} · DB ${bytes(last('db_bytes'))} · ${count(last('goroutines'))} goroutines`, rows(s, ['cpu_pct'])),
      lineFig('Backlog', 'Nodes waiting to be queried, and infohashes waiting to be fetched.', rows(s, ['frontier', 'pipeline_queue'])),
      lineFig('Queue wait', 'Median seconds a hash waited to be fetched, per minute; hashes discarded after waiting 5 minutes.', rows(s, ['pipeline_wait_p50', 'pipeline_stale'])),
      lineFig('Drops', 'Work shed under load (cumulative pipeline drops and gated fetches; event-bus drops, rate-limited inbound queries, nodes evicted from or refused by the full frontier, and last-seen updates lost to a full batch, per minute).', rows(s, ['pipeline_dropped', 'pipeline_gated', 'bus_dropped', 'queries_limited', 'frontier_evicted', 'frontier_refused', 'pipeline_touch_dropped'])),
    ]
  }

  // swap replaces the grid in one step, keeping the reader's place: the
  // scroll position, which figures' data tables are open, and keyboard focus
  // (on the same torrent row, or the same control of the same figure).
  const FOCUSABLE = 'summary, button, a[href], input, select, textarea, [tabindex]'
  // Plot wraps its charts in <figure> elements of its own, so figures are the .figure ones.
  const figTitle = (f: Element) => f.querySelector(':scope > h3')?.textContent ?? ''
  function swap(nodes: Node[]) {
    const top = view.scrollTop
    // Open <details>, by figure title and position within the figure.
    const open = new Set<string>()
    for (const f of body.querySelectorAll('.figure')) {
      f.querySelectorAll('details').forEach((d, i) => { if (d.open) open.add(`${figTitle(f)}#${i}`) })
    }
    const active = document.activeElement instanceof HTMLElement && body.contains(document.activeElement) ? document.activeElement : null
    const focused = active?.closest<HTMLElement>('[data-ih]') ?? null
    const ih = focused?.dataset.ih
    const nth = ih && focused ? [...body.querySelectorAll<HTMLElement>('[data-ih]')].filter(e => e.dataset.ih === ih).indexOf(focused) : -1
    const fig = !focused ? active?.closest('.figure') ?? null : null
    const figKey = fig && active ? { title: figTitle(fig), at: [...fig.querySelectorAll<HTMLElement>(FOCUSABLE)].indexOf(active) } : null
    body.replaceChildren(...nodes)
    for (const f of body.querySelectorAll('.figure')) {
      f.querySelectorAll('details').forEach((d, i) => { if (open.has(`${figTitle(f)}#${i}`)) d.open = true })
    }
    view.scrollTop = top
    if (ih) {
      const same = [...body.querySelectorAll<HTMLElement>('[data-ih]')].filter(e => e.dataset.ih === ih)
      ;(same[nth] ?? same[0])?.focus({ preventScroll: true })
    } else if (figKey && figKey.at >= 0) {
      const f = [...body.querySelectorAll('.figure')].find(x => figTitle(x) === figKey.title)
      f?.querySelectorAll<HTMLElement>(FOCUSABLE)[figKey.at]?.focus({ preventScroll: true })
    }
  }

  // render redraws the cached data (theme switch, resize).
  function render() {
    if (cache) swap(build(cache))
  }

  // skeleton is the placeholder while a tab loads: grey blocks where the
  // figures will be.
  const skeleton = (text: string) => h('div', { class: 'skeleton', 'aria-busy': 'true' },
    h('p', { class: 'label', role: 'status' }, text),
    ...[0, 1, 2, 3].map(() => h('div', { class: 'skeleton-block', 'aria-hidden': 'true' })))

  // failure explains what went wrong, in place, with a retry button. A 429
  // says how long to wait when the server said.
  function failure(e: unknown) {
    let msg: string
    if (e instanceof ApiError && e.status === 429) {
      msg = e.retryAfter ? `Too many requests. Try again in ${e.retryAfter} second${e.retryAfter === 1 ? '' : 's'}.` : 'Too many requests. Try again in a few seconds.'
    } else if (section === 'search') {
      msg = 'Search is unavailable right now. Try again in a few seconds.'
    } else {
      msg = 'Could not load stats right now. They refresh every minute.'
    }
    const retry = h('button', { type: 'button' }, 'retry')
    retry.addEventListener('click', () => { void load() })
    body.replaceChildren(h('div', { class: 'load-failed', role: 'alert' }, h('p', { class: 'label' }, msg), h('p', {}, retry)))
  }

  // load fetches the current tab. A user-initiated load (tab, range, search)
  // shows a skeleton at once; a background refresh keeps the old figures
  // on screen until the new ones are built, and keeps them if it fails. A
  // refresh whose data did not change leaves the DOM alone.
  let ctrl: AbortController | undefined
  let cacheSig = ''
  async function load(opts: { background?: boolean; scrub?: boolean } = {}) {
    const my = ++seq
    ctrl?.abort()
    const mine = new AbortController()
    ctrl = mine
    for (const [s, b] of tabButtons) b.setAttribute('aria-pressed', String(s === section))
    rangeSel.hidden = section === 'search' || section === 'boards' || section === 'trends'
    timelapse.show(hasSnapshots(section))
    statsTools.hidden = !hasSnapshots(section)
    diffBtn.hidden = !(section === 'network' || section === 'torrents') || at !== undefined
    if (!opts.background) {
      cache = undefined
      cacheSig = ''
      diffBtn.disabled = true
      view.scrollTop = 0
      body.replaceChildren(skeleton(section === 'search' ? 'searching…' : 'loading…'))
    }
    try {
      if (hasSnapshots(section) && !opts.scrub) void loadTimes(mine.signal)
      const d = await fetchSection(section, range, mine.signal, opts.scrub ? cache : undefined)
      // A slower, older load must never overwrite a newer one (tab or range switch mid-flight).
      if (my !== seq) return
      fetchedAt = Date.now()
      const now = new Date(fetchedAt)
      const hhmm = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`
      stamp.textContent = d.kind === 'search' ? '' : at !== undefined && hasSnapshots(section) ? 'earlier snapshot' : `updated ${hhmm}`
      diffBtn.disabled = !((d.kind === 'network' || d.kind === 'torrents') && Boolean(d.earlier)) || at !== undefined
      const sig = JSON.stringify(d)
      if (cache && sig === cacheSig && widths().key === drawnAt) return
      cache = d
      cacheSig = sig
      swap(build(d))
    } catch (e) {
      if (my !== seq || opts.background) return
      failure(e)
    }
  }

  // Rotating a phone or resizing the window redraws the charts at the new
  // width from the data already fetched, once the size settles.
  let resizeTimer: ReturnType<typeof setTimeout> | undefined
  const resizer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => {
    clearTimeout(resizeTimer)
    resizeTimer = setTimeout(() => { if (cache && widths().key !== drawnAt) render() }, 200)
  })
  resizer?.observe(body)

  const refresh = () => { if (section !== 'search' && !document.hidden) void load({ background: true }) }
  // Coming back to a tab that missed a refresh catches up straight away.
  const onVisible = () => { if (!document.hidden && Date.now() - fetchedAt >= 60_000) refresh() }
  document.addEventListener('visibilitychange', onVisible)
  void load()
  const timer = setInterval(refresh, 60_000)
  if (opts.focus ?? true) heading.focus({ preventScroll: true })

  return {
    search(q: string) {
      if (section !== 'search') previous = section
      lastQuery = q
      lastCategory = ''
      lastExt = ''
      lastMinSize = 0
      lastMaxSize = 0
      lastScraped = false
      section = 'search'
      renderResultsTab()
      navigate('push')
      void load()
    },
    apply(r: Route) {
      const before = hash()
      const routeSearch = Boolean(r.query || r.category || r.ext || (r.minSize && r.minSize > 0) || (r.maxSize && r.maxSize > 0) || r.scraped)
      if (routeSearch) {
        if (section !== 'search') previous = section
        lastQuery = r.query ?? ''
        lastCategory = r.category ?? ''
        lastExt = r.ext ?? ''
        lastMinSize = r.minSize ?? 0
        lastMaxSize = r.maxSize ?? 0
        lastScraped = r.scraped ?? false
        section = 'search'
      } else {
        lastQuery = ''
        lastCategory = ''
        lastExt = ''
        lastMinSize = 0
        lastMaxSize = 0
        lastScraped = false
        section = r.section ?? 'network'
        previous = section
        range = r.range ?? '48h'
        rangeSel.value = range
        at = r.at
        timelapse.setAt(at)
      }
      renderResultsTab()
      if (hash() !== before) void load()
    },
    hash,
    destroy() {
      seq++ // drop any load still in flight
      ctrl?.abort()
      clearInterval(timer)
      clearTimeout(resizeTimer)
      resizer?.disconnect()
      timelapse.destroy()
      window.removeEventListener('themechange', onTheme)
      window.removeEventListener('settingschange', onTheme)
      document.removeEventListener('visibilitychange', onVisible)
      view.remove()
    },
  }
}
