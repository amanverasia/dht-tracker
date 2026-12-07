import { CATEGORIES } from '../hud/feed'
import type { LensName } from './switch'

const names: readonly LensName[] = ['ring', 'graph', 'stats']

export type StatsSection = 'network' | 'protocol' | 'torrents' | 'trends' | 'boards' | 'crawler'
export type Range = '1h' | '6h' | '24h' | '48h'
export const SECTIONS: readonly StatsSection[] = ['network', 'protocol', 'torrents', 'trends', 'boards', 'crawler']
export const RANGES: readonly Range[] = ['1h', '6h', '24h', '48h']
const DEFAULT_RANGE: Range = '48h'
const MAX_QUERY = 200
const EXT_RE = /^[a-z0-9]{1,10}$/

// An Overlay is a panel shown over whichever view is open: the node page,
// the API explorer, the glossary (optionally at one topic), a network owner's
// panel, or a country's panel.
export type SettingsSection = 'appearance' | 'observatory' | 'sound' | 'time'

export type Overlay =
  | { kind: 'node' }
  | { kind: 'api' }
  | { kind: 'learn'; topic?: string }
  | { kind: 'as'; id: string }
  | { kind: 'country'; code: string }
  | { kind: 'settings'; tab?: SettingsSection }
  | { kind: 'terminal'; cmd?: string }
  | { kind: 'wire' }
  | { kind: 'almanac' }
  | { kind: 'compare'; a: string; b: string }
  | { kind: 'tour'; id?: string }

// Route is everything a URL can link to: a view; on Stats a tab, a range, a
// snapshot time or a search; on the ring an infohash to find; on ring/graph
// kiosk mode; one torrent's details; or an overlay.
export interface Route {
  lens?: LensName
  section?: StatsSection
  range?: Range
  query?: string
  category?: string
  ext?: string
  minSize?: number
  maxSize?: number
  scraped?: boolean
  torrent?: string
  // at is a snapshot time (unix seconds) the Stats timelapse shows.
  at?: number
  // key is an infohash (40 hex) the ring highlights.
  key?: string
  kiosk?: boolean
  overlay?: Overlay
}

const MAX_ID = 80

// parseHash reads a link: #ring, #graph, #stats, #stats/torrents&range=6h,
// #search=<query>, #country=DE, #api, and #t=<infohash>. Anything malformed is
// dropped, never guessed at; untrusted text only ever becomes a text node.
export function parseHash(hash: string): Route {
  const raw = hash.replace(/^#/, '')
  const t = /^t=([0-9a-f]{40})$/i.exec(raw)
  if (t?.[1]) return { torrent: t[1].toLowerCase() }
  const as = /^as=(.+)$/i.exec(raw)
  if (as?.[1]) {
    let id = ''
    try { id = decodeURIComponent(as[1]).trim() } catch { /* malformed escape */ }
    id = [...id].slice(0, MAX_ID).join('')
    return id ? { overlay: { kind: 'as', id } } : {}
  }
  const co = /^country=([a-z]{2})$/i.exec(raw)
  if (co?.[1]) return { overlay: { kind: 'country', code: co[1].toUpperCase() } }
  const low = raw.toLowerCase()
  if (low === 'node') return { overlay: { kind: 'node' } }
  if (low === 'api') return { overlay: { kind: 'api' } }
  if (low === 'wire') return { overlay: { kind: 'wire' } }
  if (low === 'almanac') return { overlay: { kind: 'almanac' } }
  const term = /^terminal(?:\/(.{1,160}))?$/i.exec(raw)
  if (term) {
    let cmd = ''
    if (term[1]) {
      try { cmd = decodeURIComponent(term[1]).trim() } catch { /* malformed escape */ }
    }
    cmd = [...cmd].slice(0, 80).join('')
    return { overlay: cmd ? { kind: 'terminal', cmd } : { kind: 'terminal' } }
  }
  const cmp = /^compare(?:=([^&]{1,80}))?$/i.exec(raw)
  if (cmp) {
    let a = 'DE'
    let b = 'US'
    if (cmp[1]) {
      const parts = cmp[1].split(',').map(p => {
        try { return decodeURIComponent(p).trim() } catch { return '' }
      }).filter(Boolean).map(p => (/^([a-z]{2}|as\d+)$/i.test(p) ? p.toUpperCase() : [...p].slice(0, 32).join('')))
      if (parts[0]) a = parts[0]
      if (parts[1]) b = parts[1]
      else if (parts[0]) b = parts[0].startsWith('AS') ? (parts[0] === 'AS24940' ? 'AS16509' : 'AS24940') : (parts[0] === 'US' ? 'DE' : 'US')
    }
    return { overlay: { kind: 'compare', a, b } }
  }
  const tour = /^tour(?:\/(intro|protocol|geography|terminal))?$/.exec(low)
  if (tour) return { overlay: tour[1] ? { kind: 'tour', id: tour[1] } : { kind: 'tour' } }
  const settings = /^settings(?:\/(appearance|observatory|sound|time))?$/.exec(low)
  if (settings) return { overlay: settings[1] ? { kind: 'settings', tab: settings[1] as SettingsSection } : { kind: 'settings' } }
  const learn = /^learn(?:\/([a-z0-9-]{1,32}))?$/.exec(low)
  if (learn) return { overlay: learn[1] ? { kind: 'learn', topic: learn[1] } : { kind: 'learn' } }
  if (/^search=/i.test(raw)) {
    const amp = raw.indexOf('&')
    const qRaw = (amp >= 0 ? raw.slice(0, amp) : raw).slice('search='.length)
    let q = ''
    try { q = decodeURIComponent(qRaw).trim() } catch { /* malformed escape */ }
    q = [...q].slice(0, MAX_QUERY).join('')
    const r: Route = { lens: 'stats' }
    if (q) r.query = q
    if (amp >= 0) {
      for (const part of raw.slice(amp + 1).split('&')) {
        const [k, v = ''] = part.split('=')
        if (k === 'cat' && CATEGORIES.includes(v)) r.category = v
        else if (k === 'ext') {
          const clean = v.replace(/^\./, '').toLowerCase()
          if (EXT_RE.test(clean)) r.ext = clean
        } else if (k === 'min' && /^\d{1,15}$/.test(v) && Number(v) > 0) r.minSize = Number(v)
        else if (k === 'max' && /^\d{1,15}$/.test(v) && Number(v) > 0) r.maxSize = Number(v)
        else if (k === 'scraped' && (v === '1' || v === 'true')) r.scraped = true
      }
    }
    return r
  }
  const [path = '', ...params] = raw.split('&')
  const [lens = '', section = ''] = path.toLowerCase().split('/')
  if (!(names as readonly string[]).includes(lens)) return {}
  const r: Route = { lens: lens as LensName }
  if (lens === 'ring') {
    for (const p of params) {
      const [k, v = ''] = p.split('=')
      if (k === 'key' && /^[0-9a-f]{40}$/i.test(v)) r.key = v.toLowerCase()
      if (k === 'kiosk' && v === '1') r.kiosk = true
    }
    return r
  }
  if (lens === 'graph') {
    for (const p of params) {
      const [k, v = ''] = p.split('=')
      if (k === 'kiosk' && v === '1') r.kiosk = true
    }
    return r
  }
  if (lens !== 'stats') return r
  if ((SECTIONS as readonly string[]).includes(section)) r.section = section as StatsSection
  for (const p of params) {
    const [k, v = ''] = p.split('=')
    if (k === 'range' && (RANGES as readonly string[]).includes(v)) r.range = v as Range
    if (k === 'at' && /^\d{9,11}$/.test(v)) r.at = Number(v)
  }
  return r
}

// statsHash writes the link for a Stats state (defaults left out, so the
// plain view stays #stats). A search or filter links to its results alone.
export function statsHash(r: {
  section?: StatsSection; range?: Range; query?: string; category?: string
  ext?: string; minSize?: number; maxSize?: number; scraped?: boolean; at?: number
}): string {
  const hasFilters = Boolean(r.category || r.ext || (r.minSize && r.minSize > 0) || (r.maxSize && r.maxSize > 0) || r.scraped)
  if (r.query || hasFilters) {
    return `#search=${encodeURIComponent(r.query ?? '')}`
      + (r.category ? `&cat=${r.category}` : '')
      + (r.ext ? `&ext=${encodeURIComponent(r.ext)}` : '')
      + (r.minSize && r.minSize > 0 ? `&min=${Math.floor(r.minSize)}` : '')
      + (r.maxSize && r.maxSize > 0 ? `&max=${Math.floor(r.maxSize)}` : '')
      + (r.scraped ? '&scraped=1' : '')
  }
  const sec = r.section && r.section !== 'network' ? `/${r.section}` : ''
  const rng = r.range && r.range !== DEFAULT_RANGE ? `&range=${r.range}` : ''
  const at = r.at ? `&at=${r.at}` : ''
  return `#stats${sec}${rng}${at}`
}

// ringHash links to the ring with an optional infohash and kiosk flag.
export const ringHash = (key?: string, kiosk?: boolean) =>
  `#ring${key ? `&key=${key}` : ''}${kiosk ? '&kiosk=1' : ''}`

// graphHash links to the graph with an optional kiosk flag.
export const graphHash = (kiosk?: boolean) => (kiosk ? '#graph&kiosk=1' : '#graph')

// overlayHash links to an overlay.
export function overlayHash(o: Overlay): string {
  if (o.kind === 'node') return '#node'
  if (o.kind === 'api') return '#api'
  if (o.kind === 'learn') return o.topic ? `#learn/${o.topic}` : '#learn'
  if (o.kind === 'country') return `#country=${o.code.toUpperCase()}`
  if (o.kind === 'settings') return o.tab ? `#settings/${o.tab}` : '#settings'
  if (o.kind === 'terminal') return o.cmd ? `#terminal/${encodeURIComponent(o.cmd)}` : '#terminal'
  if (o.kind === 'wire') return '#wire'
  if (o.kind === 'almanac') return '#almanac'
  if (o.kind === 'compare') return `#compare=${encodeURIComponent(o.a)},${encodeURIComponent(o.b)}`
  if (o.kind === 'tour') return o.id ? `#tour/${o.id}` : '#tour'
  return `#as=${encodeURIComponent(o.id)}`
}

// torrentHash links to one torrent's details.
export const torrentHash = (ih: string) => `#t=${ih}`

// lensFromHash reads the view from the URL, so a view can be linked to
// directly and the back button moves between views.
export function lensFromHash(hash: string): LensName | undefined {
  return parseHash(hash).lens
}

// isAboutHash recognises dht-tracker.esdy.cc/#about, which opens the About overlay
// over whichever view is showing.
export function isAboutHash(hash: string): boolean {
  return hash.replace(/^#/, '').toLowerCase() === 'about'
}
