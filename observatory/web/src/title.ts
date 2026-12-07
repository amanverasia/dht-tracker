import type { Overlay, Route } from './lenses/route'
import type { LensName } from './lenses/switch'

const BASE = 'Estudely DHT Tracker'
// The ring is the landing view: it keeps the page's full, shareable title.
export const HOME_TITLE = `${BASE} — watching the BitTorrent Mainline DHT, live`

const SECTION: Record<string, string> = {
  network: 'Network', protocol: 'Protocol', torrents: 'Torrents', trends: 'Trends', boards: 'Leaderboards', crawler: 'Crawler',
}

// titleFor names the page for the view (and Stats tab or search) showing, so
// history entries, tabs and bookmarks tell views apart. Search text is
// untrusted but only ever lands in document.title, which is plain text.
export function titleFor(lens: LensName, route: Route = {}): string {
  if (lens === 'ring') return route.key ? `Keyspace lookup · ${BASE}` : HOME_TITLE
  if (lens === 'graph') return `Graph · ${BASE}`
  if (route.query) return `Search: “${route.query}” · Stats · ${BASE}`
  return `${SECTION[route.section ?? 'network']} · Stats · ${BASE}`
}

// overlayTitle names the page while an overlay (node page, API explorer,
// glossary, network owner's panel, or country explorer) is open. Untrusted text
// only lands in document.title, which is plain text.
export function overlayTitle(o: Overlay): string {
  if (o.kind === 'node') return `About this node · ${BASE}`
  if (o.kind === 'api') return `API & Feeds · ${BASE}`
  if (o.kind === 'learn') return `Learn · ${BASE}`
  if (o.kind === 'country') return `Country ${o.code.toUpperCase()} · ${BASE}`
  if (o.kind === 'settings') return `Settings · ${BASE}`
  if (o.kind === 'terminal') return `Terminal · ${BASE}`
  if (o.kind === 'wire') return `KRPC Wire Teletype · ${BASE}`
  if (o.kind === 'almanac') return `DHT Broadsheet · ${BASE}`
  if (o.kind === 'compare') return `Compare ${o.a} vs ${o.b} · ${BASE}`
  if (o.kind === 'tour') return `Guided Tour · ${BASE}`
  return `Network ${o.id} · ${BASE}`
}
