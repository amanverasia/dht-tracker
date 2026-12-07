import { h } from '../dom'
import { ago, bytes } from '../format'
import type { FeedItem } from '../types'

export const glyph: Record<string, string> = { video: '▶', audio: '♪', software: '⚙', games: '◆', books: '¶', images: '▣', archives: '▤', adult: '·', other: '○' }

// The categories the feed can be filtered to (the glyph map is the set).
export const CATEGORIES = Object.keys(glyph)

interface Row { li: HTMLLIElement; btn: HTMLButtonElement; meta: HTMLSpanElement; name: HTMLSpanElement; item: FeedItem }

const rowsOf = new WeakMap<HTMLOListElement, Map<string, Row>>()

const metaText = (it: FeedItem, nowMs?: number) => `${it.category} · ${it.files} file${it.files === 1 ? '' : 's'} · ${ago(it.at, nowMs)}`

// renderFeed reconciles the feed list with items, keyed by infohash. Existing
// rows are reused (only their age text changes) and are never moved, so a
// focused row keeps keyboard focus across updates. It returns the items that
// got a new row. Names are untrusted and only ever become text nodes (via h)
// or attribute values.
export function renderFeed(list: HTMLOListElement, items: FeedItem[], arrivals: Set<string>, onOpen: (ih: string) => void): FeedItem[] {
  let rows = rowsOf.get(list)
  if (!rows) { rows = new Map(); rowsOf.set(list, rows) }
  const keep = new Set(items.map(it => it.infohash))
  for (const [ih, r] of rows) if (!keep.has(ih)) { r.li.remove(); rows.delete(ih) }

  const added: FeedItem[] = []
  items.forEach((it, i) => {
    let r = rows.get(it.infohash)
    if (r) {
      if (r.name.textContent !== it.name) r.name.textContent = it.name
      r.li.classList.toggle('masked', !!it.masked)
      r.btn.title = it.masked ? 'Title hidden (adult content)' : it.name
      r.item = it
      const t = metaText(it)
      if (r.meta.textContent !== t) r.meta.textContent = t
      if (r.li.classList.contains('new') && !arrivals.has(it.infohash)) r.li.classList.remove('new')
    } else {
      const meta = h('span', { class: 'meta' }, metaText(it))
      const name = h('span', { class: 'name' }, it.name)
      const cls = [arrivals.has(it.infohash) ? 'new' : '', it.masked ? 'masked' : ''].join(' ').trim()
      // A native button inside the <li>: the list keeps its semantics and
      // the row gets keyboard activation for free.
      const btn = h('button', { type: 'button', title: it.masked ? 'Title hidden (adult content)' : it.name },
        h('span', { 'aria-hidden': 'true' }, glyph[it.category] ?? '○'),
        name,
        h('span', { class: 'num' }, bytes(it.size)),
        meta)
      const li = h('li', { class: cls || undefined }, btn)
      btn.addEventListener('click', () => onOpen(it.infohash))
      r = { li, btn, meta, name, item: it }
      rows.set(it.infohash, r)
      added.push(it)
    }
    // Only rows out of place are inserted; with a prepend-only feed that is
    // just the new ones, so reused rows are never detached.
    const at = list.children[i] ?? null
    if (at !== r.li) list.insertBefore(r.li, at)
  })
  return added
}

// refreshAges rewrites the age text of the rows already on screen from the
// items they were last rendered with. It never adds, removes or moves a row,
// so it is safe while the feed is held (paused, hovered or focused).
export function refreshAges(list: HTMLOListElement, nowMs: number = Date.now()): void {
  const rows = rowsOf.get(list)
  if (!rows) return
  for (const r of rows.values()) {
    const t = metaText(r.item, nowMs)
    if (r.meta.textContent !== t) r.meta.textContent = t
  }
}

// filterFeed keeps the items of one category and optional client-side watch
// text. Masked and adult rows never match a watch query.
export function filterFeed(items: FeedItem[], cat: string, watch = ''): FeedItem[] {
  const byCat = cat ? items.filter(it => it.category === cat) : items
  const needle = watch.trim().toLowerCase()
  if (!needle) return byCat
  return byCat.filter(it => !it.masked && it.category !== 'adult' && it.name.toLowerCase().includes(needle))
}

const CAT_KEY = 'hud:feed-cat'

// readCategory returns the remembered category, or '' (All) when nothing, an
// unknown value, or no usable storage is found.
export function readCategory(): string {
  try {
    const v = localStorage.getItem(CAT_KEY) ?? ''
    return CATEGORIES.includes(v) ? v : ''
  } catch { return '' }
}

export function writeCategory(cat: string): void {
  try { localStorage.setItem(CAT_KEY, cat) } catch { /* ignore */ }
}
