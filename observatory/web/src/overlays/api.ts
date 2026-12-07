import { h } from '../dom'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'

interface EndpointDoc {
  method: string
  path: string
  ttl: string
  note: string
}

const ENDPOINTS: EndpointDoc[] = [
  { method: 'GET', path: '/api/live?lite=1', ttl: '2s', note: 'Latest KPI counts, ring slice intensities and recent torrents' },
  { method: 'GET', path: '/api/series/batch?metric=nodes_alive&range=24h', ttl: '60s', note: 'Per-minute metrics across 1h, 6h, 24h or 48h' },
  { method: 'GET', path: '/api/distributions', ttl: '60s', note: 'Latest 5m network & torrent snapshot (?at=<unix> for timelapse)' },
  { method: 'GET', path: '/api/insights', ttl: '120s', note: 'Hourly category counts, lifetimes, treemap, swarm health & sources' },
  { method: 'GET', path: '/api/countries', ttl: '60s', note: 'Alive nodes, hosting split & BEP rates by country (>=5 floor)' },
  { method: 'GET', path: '/api/asns', ttl: '60s', note: 'Top 50 autonomous systems with country & client mixes (>=5 floor)' },
  { method: 'GET', path: '/api/ecosystem', ttl: '60s', note: 'Client BEP 51/42 matrix, exotic clients, churn & prefix RTT curve' },
  { method: 'GET', path: '/api/referrals', ttl: '60s', note: 'Cross-border & hosting referral flows (>=5 floor)' },
  { method: 'GET', path: '/api/archive?days=30', ttl: '300s', note: 'Daily macro rollups kept across 30, 90 or 365 days' },
  { method: 'GET', path: '/api/keyspace', ttl: '10s', note: '360 slice node density, CV uniformity score & anomaly hot slices' },
  { method: 'GET', path: '/api/lookups', ttl: '5s', note: 'Last 5 anonymised get_peers lookups as slice paths' },
  { method: 'GET', path: '/api/search?q=ubuntu&ext=iso&scraped=1', ttl: '30s', note: '48h search with optional category, ext, min_size, max_size & scraped' },
  { method: 'GET', path: '/api/node', ttl: '15s', note: 'Crawler rate caps, routing bucket fill & drop counters' },
  { method: 'GET', path: '/api/wire?method=&limit=50', ttl: '1s', note: 'Recent anonymised KRPC protocol frames & spaced bencode summaries' },
  { method: 'GET', path: '/og.png · /og.svg', ttl: '300s', note: 'Dynamic 1200×630 Open Graph preview card built from live telemetry' },
  { method: 'GET', path: '/txt · / (curl)', ttl: '2s', note: 'ANSI terminal dashboard (?plain=1&width=84 strips colour codes)' },
  { method: 'GET', path: '/help · /oneline', ttl: '2s', note: 'Terminal command cheat-sheet & compact script status (?format=txt|json|tsv)' },
  { method: 'GET', path: '/map · /ring', ttl: '10s', note: 'Braille solar-terminator world map and 160-bit keyspace ring' },
  { method: 'GET', path: '/live · /seismo · /wire', ttl: 'stream', note: 'Live ANSI streaming ticker, sparkline seismograph, and KRPC wire (?once=1)' },
  { method: 'GET', path: '/country/DE · /as/AS24940', ttl: '60s', note: 'Terminal country/ASN briefs & head-to-head /compare/DE/US view' },
  { method: 'GET', path: '/hash/{phrase} · /key/{hex}', ttl: '10s', note: 'SHA-1 coordinate lookup & local slice neighbourhood count' },
  { method: 'GET', path: '/search/{q} · /top · /recent', ttl: '30s', note: 'Terminal search & torrent listings (adult/denylist hidden)' },
  { method: 'GET', path: '/metrics.txt', ttl: '5s', note: 'Prometheus / OpenMetrics text exposition' },
  { method: 'GET', path: '/feeds/recent.xml', ttl: '300s', note: 'RSS feed of newest torrents (adult & denylist excluded)' },
  { method: 'GET', path: '/feeds/recent.json', ttl: '300s', note: 'JSON Feed of newest torrents (?category= & ?q=)' },
  { method: 'GET', path: '/badge.svg?metric=nodes', ttl: '60s', note: 'Embeddable live SVG badge (metric=nodes|torrents|qps|bytes&label=)' },
]

function copyBox(label: string, text: string): HTMLElement {
  const btn = h('button', { type: 'button', class: 'btn-inline' }, 'Copy')
  btn.addEventListener('click', () => {
    void navigator.clipboard?.writeText(text).then(() => {
      btn.textContent = 'Copied'
      setTimeout(() => { if (btn.isConnected) btn.textContent = 'Copy' }, 1500)
    }).catch(() => { /* clipboard unavailable */ })
  })
  return h('div', { class: 'snippet-wrap' },
    h('div', { class: 'snippet-head' }, h('span', { class: 'label' }, label), btn),
    h('pre', { class: 'snippet' }, h('code', {}, text)),
  )
}

export function show(hooks: { onClose: () => void }) {
  const panel = openPanel({
    id: 'api',
    title: 'Public API, feeds & badges',
    isOwn: hash => parseHash(hash).overlay?.kind === 'api',
    onClose: hooks.onClose,
  })

  const origin = location.origin && location.origin !== 'null' ? location.origin : 'https://dht-tracker.esdy.cc'
  const metricSel = h('select', { 'aria-label': 'Badge metric' },
    h('option', { value: 'nodes' }, 'Alive nodes'),
    h('option', { value: 'torrents' }, '48h torrents'),
    h('option', { value: 'qps' }, 'Queries/sec'),
    h('option', { value: 'bytes' }, 'Indexed bytes'),
  ) as HTMLSelectElement
  const previewImg = h('img', { src: '/badge.svg?metric=nodes', alt: 'Live observatory badge', class: 'badge-preview', height: '20' }) as HTMLImageElement
  const badgeCode = h('code', {}, `![DHT alive](${origin}/badge.svg?metric=nodes)`)
  const badgeCopy = h('button', { type: 'button', class: 'btn-inline' }, 'Copy')
  const updateBadge = () => {
    const m = metricSel.value || 'nodes'
    previewImg.src = `/badge.svg?metric=${encodeURIComponent(m)}`
    badgeCode.textContent = `![DHT ${m}](${origin}/badge.svg?metric=${m})`
  }
  metricSel.addEventListener('change', updateBadge)
  badgeCopy.addEventListener('click', () => {
    void navigator.clipboard?.writeText(badgeCode.textContent ?? '').then(() => {
      badgeCopy.textContent = 'Copied'
      setTimeout(() => { if (badgeCopy.isConnected) badgeCopy.textContent = 'Copy' }, 1500)
    }).catch(() => { /* clipboard unavailable */ })
  })

  panel.body.replaceChildren(
    h('p', {}, 'Read-only JSON, XML and SVG endpoints served with zero cookies; responses never contain IP addresses. Requests are kept in a 7-day server access log (see About → Privacy). Unrecognised query parameters return 400 so edge caches stay clean.'),
    h('section', {},
      h('h3', {}, 'Endpoints'),
      h('div', { class: 'api-table-wrap' },
        h('table', { class: 'api-table' },
          h('thead', {}, h('tr', {}, h('th', {}, 'Route'), h('th', {}, 'Cache'), h('th', {}, 'Description'))),
          h('tbody', {}, ...ENDPOINTS.map(e => h('tr', {},
            h('td', {}, h('code', {}, e.path)),
            h('td', { class: 'num' }, e.ttl),
            h('td', {}, e.note),
          ))),
        ),
      ),
    ),
    h('section', {},
      h('h3', {}, 'Live SVG badge'),
      h('div', { class: 'badge-controls' }, metricSel, previewImg),
      h('div', { class: 'snippet-wrap' },
        h('div', { class: 'snippet-head' }, h('span', { class: 'label' }, 'Markdown badge snippet'), badgeCopy),
        h('pre', { class: 'snippet' }, badgeCode),
      ),
    ),
    h('section', {},
      h('h3', {}, 'Terminal & curl Observatory'),
      h('p', {}, 'Auto-detects curl, wget, HTTPie, and text/plain requests at ', h('code', {}, '/'), '. Or use the ', h('a', { href: '#terminal' }, 'built-in browser terminal'), '.'),
      copyBox('Interactive dashboard, Braille map & streaming wire via curl', `curl ${origin}\ncurl -s ${origin}/map?plain=1\ncurl -N ${origin}/wire`),
      copyBox('Query protocol health & country aggregates with curl', `curl -s "${origin}/api/countries" | jq '.countries[:5]'`),
      copyBox('Embed live mini-ring iframe', `<iframe src="${origin}/embed" title="Estudely DHT Tracker" width="320" height="260" style="border:0" loading="lazy"></iframe>`),
    ),
  )
}
