import { getNodeStatus } from '../api'
import { h } from '../dom'
import { count, pct } from '../format'
import { helpLink } from '../help'
import { parseHash } from '../lenses/route'
import { meter, openPanel } from '../overlay'
import type { NodeStatus } from '../types'

const REFRESH_MS = 15_000

function uptime(s: number): string {
  const d = Math.floor(s / 86400), hr = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60)
  return d ? `${d}d ${hr}h` : hr ? `${hr}h ${m}m` : `${m}m`
}

const num = (n: number) => count(Math.round(n))
const rate = (n: number) => (n >= 10 ? String(Math.round(n)) : n.toFixed(1))

// render builds the node page from one status: the configured caps next to
// what the node did, so a reader can judge how politely it behaves.
export function render(n: NodeStatus): Node[] {
  const c = n.config
  const d = n.dropped
  const buckets = n.table.buckets
  const capacity = Math.max(1, n.table.bucketCapacity)
  const fill = h('div', { class: 'bucket-fill', role: 'list', 'aria-label': 'Routing table fill by bucket' },
    ...buckets.map(b => h('div', { role: 'listitem', class: 'bucket' },
      h('span', { class: 'label' }, `${b.prefix}`),
      h('meter', { min: 0, max: capacity, value: b.count, 'aria-label': `bucket ${b.prefix}: ${b.count} of ${capacity} nodes` }),
      h('span', { class: 'num' }, `${b.count}`))))
  return [
    h('p', { class: 'label' }, `build ${n.version || 'unknown'} · up ${n.uptimeSeconds ? uptime(n.uptimeSeconds) : '—'} · figures cover the last ${d.windowMinutes} minutes`),
    h('p', {}, 'This site is one ordinary node among millions. It is not allowed to hammer anyone, and these are the limits it holds itself to, beside what it actually did.'),
    h('section', {}, h('h3', {}, 'Traffic against its caps'),
      meter('queries and replies out / s', n.rates.packetsOutPerSecond, c.packetsPerSecond, `${rate(n.rates.packetsOutPerSecond)} of ${num(c.packetsPerSecond)} allowed`),
      meter('packets in / s', n.rates.packetsInPerSecond, Math.max(c.inboundPerSecond, n.rates.packetsInPerSecond), `${rate(n.rates.packetsInPerSecond)} (inbound queries answered up to ${num(c.inboundPerSecond)}/s)`),
      h('p', { class: 'label' }, `Our own queries: ${rate(n.rates.queriesPerSecond)}/s · answered ${pct(n.rates.responseRate)} · at most ${c.queriesPerSourcePerMinute} per address per minute, one at a time · ${c.crawlWorkers} crawl workers · ${c.fetchConcurrency} metadata fetches at once`)),
    h('section', {}, h('h3', {}, 'What it refused or lost'),
      h('dl', { class: 'kv' },
        h('dt', {}, 'inbound queries dropped (rate limit)'), h('dd', { class: 'num' }, num(d.inboundLimited)),
        h('dt', {}, '… of which per-source (over 5/s)'), h('dd', { class: 'num' }, num(d.inboundLimitedPerSource)),
        h('dt', {}, '… of which over the global cap'), h('dd', { class: 'num' }, num(d.inboundLimitedGlobal)),
        h('dt', {}, 'malformed replies ignored'), h('dd', { class: 'num' }, num(d.malformedReplies)),
        h('dt', {}, 'metadata dials refused (non-public peers)'), h('dd', { class: 'num' }, num(d.metadataDialsRefused))),
      h('p', { class: 'label' }, 'Queries over a limit are dropped without a reply, so a spoofed sender cannot use this node to amplify traffic. Replies and peers on private or reserved ranges are never contacted.')),
    h('section', {}, h('h3', {}, `Routing table: ${n.table.size} nodes`),
      h('p', { class: 'label' }, `One bucket per shared-prefix length with our own ID (holds up to ${capacity}); we show how full each is, never whose.`),
      buckets.length ? fill : h('p', { class: 'label' }, 'empty so far')),
    h('section', {}, h('h3', {}, 'Queues'),
      h('dl', { class: 'kv' },
        h('dt', {}, 'nodes waiting to be queried'), h('dd', { class: 'num' }, num(n.queues.frontier)),
        h('dt', {}, 'hashes waiting to be fetched'), h('dd', { class: 'num' }, num(n.queues.fetchQueue)),
        h('dt', {}, 'median wait before a fetch'), h('dd', { class: 'num' }, `${rate(n.queues.fetchWaitP50Seconds)} s`),
        h('dt', {}, 'hashes held back until a second node reports them'), h('dd', { class: 'num' }, num(n.queues.sightings)),
        h('dt', {}, 'fetches gated by the memory budget (total)'), h('dd', { class: 'num' }, num(n.queues.gated)))),
    h('p', { class: 'label' }, 'No node ID, address or port is shown here. ', helpLink('politeness', 'how polite this node is'), ' ', h('a', { href: '#stats/crawler' }, 'Full charts in Stats')),
  ]
}

// show opens "About this node" and keeps it fresh while it is open.
export function show(_arg: undefined, hooks: { onClose: () => void }) {
  let timer: ReturnType<typeof setInterval> | undefined
  const panel = openPanel({ id: 'node', title: 'About this node', isOwn: hash => parseHash(hash).overlay?.kind === 'node',
    onClose: () => { clearInterval(timer); hooks.onClose() } })
  panel.body.replaceChildren(h('p', { role: 'status' }, 'Loading…'))
  const load = () => getNodeStatus().then(n => {
    if (!panel.dialog.isConnected) return
    panel.body.replaceChildren(...render(n))
  }).catch(() => {
    if (panel.dialog.isConnected && !panel.body.querySelector('section')) panel.body.replaceChildren(h('p', {}, 'Could not load the node status. Try again in a moment.'))
  })
  void load()
  timer = setInterval(() => { if (!document.hidden) void load() }, REFRESH_MS)
}
