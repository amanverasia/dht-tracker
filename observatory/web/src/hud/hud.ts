import { getDistributions } from '../api'
import { rankRows } from '../charts/rank'
import { h } from '../dom'
import { ago, bytes, count, pct } from '../format'
import type { Status, Store } from '../store'
import { aboutSeen, markAboutSeen } from '../about'
import { cycleTheme } from '../theme'
import { creditNodes } from '../credit'
import { siteLinks } from '../links'
import type { Bucket, FeedItem, Snapshot } from '../types'
import { openDetail } from './detail'
import { CATEGORIES, filterFeed, glyph, readCategory, refreshAges, renderFeed, writeCategory } from './feed'
import { sparkPath } from './spark'

type Lens = 'ring' | 'graph' | 'stats'

interface Callbacks {
  lens: () => Lens
  simulation?: boolean
  onLens: (l: Lens) => void
  onSearch: (q: string) => void
  onAbout: () => void
  onSettings?: () => void
  onTerminal?: () => void
  onPalette?: () => void
  // onRetry is the offline status's "Retry now" button.
  onRetry?: () => void
  // before is where the HUD goes in app (the view's <main>), so the top bar
  // comes first in Tab order; appended last when absent.
  before?: Node | null
}

const SVG = 'http://www.w3.org/2000/svg'
const STATUS_TEXT: Record<Status, string> = { connecting: 'connecting…', live: 'live', polling: 'live connection lost, polling', busy: 'busy, polling', reconnecting: 'reconnecting…', offline: 'offline' }

// What each HUD number means (our own text). The funnel's "found" counts
// every sighting, so most of it is never fetched: see "not fetched".
const DEFS: Record<string, string> = {
  'nodes alive': 'DHT computers that answered or queried the crawler in the last 15 minutes.',
  'torrents · 48h': 'Torrents whose name and file list the crawler fetched, kept for a rolling 48 hours.',
  'queries / s': 'DHT queries the crawler sends each second.',
  'bytes indexed': 'The combined size of those torrents: what they would take to download, not what is stored here.',
  found: 'Infohash sightings in the last hour. A torrent reported by many nodes counts each time.',
  fetched: 'Torrents whose name and file list were fetched from a peer in the last hour.',
  failed: 'Fetches tried in the last hour where no peer delivered the metadata.',
  'not fetched': 'Sightings that needed no fetch: torrents already stored or being fetched, recent failures, and sampled hashes waiting for a second node to report them.',
}
const ANNOUNCE_MS = 15_000

function collapsible(name: string, title: string, cls: string, ...body: Node[]) {
  let collapsed = false
  try { collapsed = localStorage.getItem('hud:' + name) === '1' } catch { /* default */ }
  // The id and tabindex let a phone's sheet button point at the panel and
  // move focus into it.
  const panel = h('section', { class: `panel ${cls}`, id: `hud-${name}`, tabindex: -1, 'data-collapsed': String(collapsed), 'aria-label': title })
  const btn = h('button', { 'aria-expanded': String(!collapsed), title: 'collapse' }, collapsed ? '+' : '–')
  btn.addEventListener('click', () => {
    collapsed = !collapsed
    panel.dataset.collapsed = String(collapsed)
    btn.textContent = collapsed ? '+' : '–'
    btn.setAttribute('aria-expanded', String(!collapsed))
    try { localStorage.setItem('hud:' + name, collapsed ? '1' : '0') } catch { /* ignore */ }
  })
  panel.append(h('div', { class: 'panel-head' }, h('span', { class: 'label' }, title), btn), ...body)
  return panel
}

// rankList renders ranked rows; labels (countries, AS orgs, clients) are untrusted text.
function rankList(buckets: Bucket[] | undefined, n = 8, linkFor?: (key: string) => string | undefined) {
  const rows = rankRows(buckets, n)
  if (!rows.length) return h('p', { class: 'label' }, 'waiting for the first snapshot (every 5 min)…')
  return h('div', { class: 'rank' }, ...rows.flatMap((r, idx) => {
    const key = buckets?.[idx]?.key
    const href = key && key !== 'other' && key !== '??' ? linkFor?.(key) : undefined
    const name = href ? h('a', { href, class: 'entity-link' }, r.label) : h('span', {}, r.label)
    return [
      name, h('span', { class: 'num' }, count(r.count)),
      h('div', { class: 'bar' }, h('span', { style: `width:${(r.share * 100).toFixed(1)}%` })),
    ]
  }))
}

// typing is true when a key goes to a text field, where shortcuts must not fire.
const typing = (t: EventTarget | null) =>
  t instanceof HTMLElement && (t.isContentEditable || t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT')

export interface Hud {
  // setLens syncs the Ring/Graph buttons with a lens change made elsewhere
  // (for example the graph fallback's "Back to the ring").
  setLens(l: Lens): void
  // hideHint removes the first-visit "New here?" line (About was opened).
  hideHint(): void
}

export function mountHud(app: HTMLElement, store: Store, cb: Callbacks): Hud {
  const hud = h('div', { class: 'hud', 'data-sheet': 'none', 'data-lens': cb.lens() })

  // top bar
  const ringBtn = h('button', { 'aria-pressed': String(cb.lens() === 'ring') }, '◯ Ring')
  const graphBtn = h('button', { 'aria-pressed': String(cb.lens() === 'graph') }, '✳ Graph')
  const statsBtn = h('button', { 'aria-pressed': String(cb.lens() === 'stats') }, '▤ Stats')
  // The floating panels would cover the charts, so CSS hides them while
  // data-lens is "stats".
  const syncLens = (l: Lens) => {
    ringBtn.setAttribute('aria-pressed', String(l === 'ring'))
    graphBtn.setAttribute('aria-pressed', String(l === 'graph'))
    statsBtn.setAttribute('aria-pressed', String(l === 'stats'))
    hud.dataset.lens = l
  }
  const setLens = (l: Lens) => { syncLens(l); cb.onLens(l) }
  if (cb.simulation) {
    for (const button of [ringBtn, graphBtn, statsBtn]) button.setAttribute('aria-pressed', 'false')
  }
  ringBtn.addEventListener('click', () => setLens('ring'))
  graphBtn.addEventListener('click', () => setLens('graph'))
  statsBtn.addEventListener('click', () => setLens('stats'))
  const input = h('input', { type: 'search', placeholder: 'name, path, or infohash (6+ hex)…', 'aria-label': 'Search names, file paths, or infohashes from the last 48 hours', maxlength: 200 })
  const clearBtn = h('button', { type: 'button', class: 'search-clear', 'aria-label': 'Clear search', title: 'Clear search', hidden: true }, '✕')
  const form = h('form', { role: 'search' }, input, clearBtn, h('button', { type: 'submit' }, 'search'))
  form.addEventListener('submit', e => { e.preventDefault(); const q = input.value.trim(); if (q) cb.onSearch(q) })
  const syncClear = () => { clearBtn.hidden = input.value === '' }
  const clearInput = () => { input.value = ''; syncClear(); input.focus() }
  input.addEventListener('input', syncClear)
  clearBtn.addEventListener('click', clearInput)
  // Escape empties the box first; with nothing typed it leaves the field.
  input.addEventListener('keydown', e => {
    if (e.key !== 'Escape') return
    if (input.value) { e.preventDefault(); clearInput() } else input.blur()
  })
  // The button says what it is, not just the mode, and its name says what a
  // click will do.
  const paletteBtn = h('button', { type: 'button', class: 'palette-btn', title: 'Quick jump palette (⌘K / Ctrl+K)', 'aria-label': 'Open command palette' }, '⌘K')
  paletteBtn.addEventListener('click', () => cb.onPalette?.())
  const termBtn = h('button', { type: 'button', class: 'term-btn', title: 'Open built-in terminal (`)', 'aria-label': 'Open terminal' }, '>_')
  termBtn.addEventListener('click', () => { if (cb.onTerminal) cb.onTerminal(); else location.hash = '#terminal' })
  const settingsBtn = h('button', { type: 'button', class: 'settings-btn', title: 'Settings: themes, overlays, sound & time (,)', 'aria-label': 'Open settings' }, '⚙ Settings')
  settingsBtn.addEventListener('click', () => { if (cb.onSettings) cb.onSettings(); else location.hash = '#settings' })
  const status = h('span', { class: 'status', 'data-state': cb.simulation ? 'simulation' : store.status, role: 'status' },
    cb.simulation ? 'simulation' : STATUS_TEXT[store.status])
  const retryBtn = h('button', { type: 'button', class: 'retry-now', hidden: true }, 'Retry now')
  retryBtn.addEventListener('click', () => cb.onRetry?.())
  const hhmmss = (ms: number) => new Date(ms).toTimeString().slice(0, 8)
  const statusText = (st: Status) =>
    st === 'offline' ? (store.lastFrameAt ? `offline · last update ${hhmmss(store.lastFrameAt)}` : 'offline · no data yet') : STATUS_TEXT[st]
  const aboutBtn = h('button', { title: 'What am I looking at?', 'aria-label': 'About this site' }, '? About')
  aboutBtn.addEventListener('click', () => cb.onAbout())
  const lab = h('a', { href: '/lab', class: 'lab-link', 'aria-current': cb.simulation ? 'page' : undefined }, 'Lookup Lab')
  const top = h('header', { class: 'panel topbar' }, h('h1', {}, h('span', { class: 'kicker' }, 'Estudely '), 'DHT Tracker'), ringBtn, graphBtn, statsBtn, lab, form, paletteBtn, termBtn, settingsBtn, aboutBtn, status, retryBtn)
  // First visit only: one quiet line pointing at About, until opened or dismissed.
  let hint: HTMLElement | null = null
  if (!aboutSeen()) {
    const open = h('button', { class: 'hint-open' }, 'New here? What am I looking at? →')
    const dismiss = h('button', { class: 'close', 'aria-label': 'Dismiss' }, '✕')
    // A full-width row inside the top bar: in normal flow, so it pushes
    // everything placed from --top-h down instead of covering it.
    hint = h('div', { class: 'hint' }, open, dismiss)
    open.addEventListener('click', () => cb.onAbout())
    dismiss.addEventListener('click', () => { markAboutSeen(); hideHint() })
  }
  const hideHint = () => { hint?.remove(); hint = null }
  if (hint) top.append(hint)
  hud.append(top)
  app.insertBefore(hud, cb.before ?? null)
  if (typeof ResizeObserver !== 'undefined') {
    new ResizeObserver(() => { document.documentElement.style.setProperty('--top-h', `${top.offsetHeight}px`) }).observe(top)
  }

  let pauseFeed: (() => void) | undefined
  // These shortcuts are available anywhere the header is mounted.
  document.addEventListener('keydown', e => {
    if (!hud.isConnected || e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return
    if (typing(e.target) || document.querySelector('dialog[open]')) return
    const act: Record<string, (() => void) | undefined> = {
      '/': () => input.focus(),
      r: () => setLens('ring'),
      g: () => setLens('graph'),
      s: () => setLens('stats'),
      t: () => { cycleTheme() },
      ',': () => settingsBtn.click(),
      '`': () => termBtn.click(),
      p: pauseFeed,
      '?': () => cb.onAbout(),
    }
    const fn = act[e.key]
    if (!fn) return
    e.preventDefault()
    fn()
  })
  if (cb.simulation) return { setLens: syncLens, hideHint }

  // KPIs + funnel. Each number has a definition: as a tooltip on its row,
  // and in a "what these mean" disclosure that keyboard and touch reach.
  const kNodes = h('b', { class: 'num' }, '—'), kTorrents = h('b', { class: 'num' }, '—'), kQps = h('b', { class: 'num' }, '—'), kBytes = h('b', { class: 'num' }, '—')
  const funnel = h('div', { class: 'funnel' })
  const kpi = (term: string, value: HTMLElement) => h('div', { class: 'kpi', title: DEFS[term] }, h('span', { class: 'label' }, term), value)
  const defs = h('details', { class: 'defs' }, h('summary', {}, 'what these numbers mean'),
    h('dl', {}, ...Object.entries(DEFS).flatMap(([t, d]) => [h('dt', {}, t), h('dd', {}, d)])))
  const kpis = collapsible('kpis', 'right now', 'kpis',
    kpi('nodes alive', kNodes), kpi('torrents · 48h', kTorrents), kpi('queries / s', kQps), kpi('bytes indexed', kBytes),
    h('span', { class: 'label' }, 'discovery funnel · last hour'), funnel, defs)

  // network tabs
  const tabNames = ['geo', 'isp', 'clients'] as const
  type Tab = typeof tabNames[number]
  let snap: Snapshot | null = null
  let tab: Tab = 'geo'
  const tabBody = h('div', {})
  // The breakdown is a snapshot taken every 5 minutes, so say how old it is.
  const snapAge = h('p', { class: 'label snap-age' })
  const renderAge = () => { snapAge.textContent = snap?.at ? `snapshot · updated ${ago(snap.at)}` : 'snapshot · every 5 min' }
  const renderTabs = () => {
    renderAge()
    if (tab === 'geo') tabBody.replaceChildren(rankList(snap?.countries, 10, k => `#country=${k.toUpperCase()}`))
    else if (tab === 'isp') {
      const host = snap?.hosting ?? []
      const total = host.reduce((s, b) => s + b.count, 0) || 1
      tabBody.replaceChildren(h('p', { class: 'label' }, host.map(b => `${b.label || b.key} ${pct(b.count / total)}`).join(' · ') || ' '), rankList(snap?.asns, 10, k => `#as=${encodeURIComponent(k)}`))
    } else tabBody.replaceChildren(rankList(snap?.clients, 10))
  }
  const tabBtns = tabNames.map(t => {
    const b = h('button', { 'aria-pressed': String(t === tab) }, { geo: 'Geography', isp: 'ISPs', clients: 'Clients' }[t])
    b.addEventListener('click', () => {
      tab = t
      tabBtns.forEach((x, i) => { x.setAttribute('aria-pressed', String(tabNames[i] === t)) })
      renderTabs()
    })
    return b
  })
  const tabs = collapsible('tabs', 'the network', 'tabs', h('div', { class: 'tabbar' }, ...tabBtns), snapAge, tabBody)
  // A hidden tab fetches nothing and touches no DOM; it catches up on return.
  let snapAt = 0
  const loadSnap = async () => {
    snapAt = Date.now()
    try { snap = await getDistributions(); if (!document.hidden) renderTabs() } catch { /* retry next round */ }
  }
  renderTabs()
  void loadSnap()
  setInterval(() => { if (!document.hidden) void loadSnap() }, 60_000)
  setInterval(() => { if (!document.hidden) renderAge() }, 30_000)

  // sparklines
  const sparkRow = (label: string) => {
    const path = document.createElementNS(SVG, 'path')
    const svg = document.createElementNS(SVG, 'svg')
    svg.setAttribute('viewBox', '0 0 100 20')
    svg.setAttribute('preserveAspectRatio', 'none')
    svg.setAttribute('aria-hidden', 'true')
    svg.append(path)
    const val = h('span', { class: 'num' }, '—')
    return { row: h('div', { class: 'spark' }, h('span', { class: 'label' }, label), svg, val), path, val }
  }
  const sq = sparkRow('queries/s'), sd = sparkRow('discovered/s'), sr = sparkRow('response rate')
  const sparks = collapsible('sparks', 'last 2 minutes', 'sparks', sq.row, sd.row, sr.row)

  // feed
  // The list itself is not a live region (it updates every second); new
  // arrivals are summarised in a small, throttled one instead.
  const list = h('ol', {})
  const announce = h('div', { class: 'sr-only', role: 'status', 'aria-live': 'polite' })
  // New rows would shift the list under the pointer, so it holds still while
  // the pointer is over the feed, a row has focus, or it is paused; a pill
  // says how many rows wait and shows them on click.
  const pauseBtn = h('button', { class: 'feed-pause', 'aria-pressed': 'false' }, '❚❚ pause')
  pauseFeed = () => pauseBtn.click()
  const pill = h('button', { class: 'feed-pill', hidden: true })
  const watchInput = h('input', { type: 'search', class: 'feed-watch', placeholder: 'watch filter…', 'aria-label': 'Filter live stream', maxlength: 80 }) as HTMLInputElement
  // Category chips filter what is shown, not what is collected. '' is All.
  let cat = readCategory()
  let watch = ''
  const chips = ['', ...CATEGORIES].map(c => {
    const b = h('button', { class: 'feed-cat', 'aria-pressed': String(c === cat) }, c === '' ? 'All' : `${glyph[c]} ${c}`)
    b.addEventListener('click', () => {
      cat = c
      writeCategory(c)
      for (const x of chips) x.setAttribute('aria-pressed', String(x === b))
      flushOnce = true
      render()
    })
    return b
  })
  watchInput.addEventListener('input', () => {
    watch = watchInput.value
    flushOnce = true
    render()
  })
  const feed = collapsible('feed', 'torrents flowing through', 'feed', h('div', { class: 'feed-tools' }, pauseBtn, pill, watchInput),
    h('div', { class: 'feed-cats', role: 'group', 'aria-label': 'Filter the feed by category' }, ...chips), list, announce)
  let paused = false, hovered = false, focused = false, flushOnce = false
  let shown = new Set<string>()
  let shownFeedRevision = store.feedRevision
  const held = () => paused || hovered || focused
  const release = () => { if (!held()) schedule() }
  pauseBtn.addEventListener('click', () => {
    paused = !paused
    pauseBtn.setAttribute('aria-pressed', String(paused))
    pauseBtn.textContent = paused ? '▶ resume' : '❚❚ pause'
    release()
  })
  pill.addEventListener('click', () => { flushOnce = true; render() })
  // Only a mouse holds the feed still: a tap sets no hover, and on touch the
  // emulated enter would freeze the feed until the next tap elsewhere.
  const isMouse = (e: Event) => (e as PointerEvent).pointerType === 'mouse'
  feed.addEventListener('pointerenter', e => { if (isMouse(e)) hovered = true })
  feed.addEventListener('pointerleave', e => { if (isMouse(e)) { hovered = false; release() } })
  list.addEventListener('focusin', () => { focused = true })
  list.addEventListener('focusout', e => { focused = list.contains(e.relatedTarget as Node | null); release() })
  let unannounced = 0
  let lastAnnounce = 0
  let primed = false

  const footer = h('div', { class: 'footer' }, h('span', { class: 'footer-lead' }, 'watching the BitTorrent Mainline DHT, live · '), h('a', { href: 'https://db-ip.com', rel: 'noopener' }, 'IP geolocation by DB-IP'),
    h('span', { class: 'footer-lead site-links' }, ' · ', ...siteLinks()), h('div', { class: 'footer-credit' }, ...creditNodes()))
  const sheetNames = ['kpis', 'tabs', 'sparks', 'feed'] as const
  const panels = { kpis, tabs, sparks, feed }
  // On phones each panel is a bottom sheet, disclosed by its button: opening
  // one moves focus into it, and Escape closes it and returns to the button.
  // Sheets are only as tall as their content (up to 42vh), so the bar is
  // placed from the open sheet's measured height (--sheet-h).
  const syncSheetHeight = () => {
    const open = panels[hud.dataset.sheet as typeof sheetNames[number]]
    if (open) hud.style.setProperty('--sheet-h', `${open.offsetHeight}px`)
    else hud.style.removeProperty('--sheet-h')
  }
  const openSheet = (name: typeof sheetNames[number] | 'none') => {
    hud.dataset.sheet = name
    syncSheetHeight()
    sheetBtns.forEach((x, i) => { x.setAttribute('aria-expanded', String(name === sheetNames[i])) })
    if (name !== 'none') panels[name].focus({ preventScroll: true })
  }
  const sheetBtns = sheetNames.map(name => {
    const b = h('button', { 'aria-expanded': 'false', 'aria-controls': `hud-${name}` }, { kpis: 'KPIs', tabs: 'Network', sparks: 'Rates', feed: 'Feed' }[name])
    b.addEventListener('click', () => openSheet(hud.dataset.sheet === name ? 'none' : name))
    return b
  })
  const sheet = h('nav', { class: 'sheetbar', 'aria-label': 'Panels' }, ...sheetBtns)
  hud.addEventListener('keydown', e => {
    const open = sheetNames.indexOf(hud.dataset.sheet as typeof sheetNames[number])
    if (e.key !== 'Escape' || open < 0) return
    e.preventDefault()
    openSheet('none')
    sheetBtns[open]?.focus()
  })

  hud.append(kpis, tabs, sparks, feed, sheet, footer)
  if (typeof ResizeObserver !== 'undefined') {
    const sheets = new ResizeObserver(syncSheetHeight)
    for (const p of Object.values(panels)) sheets.observe(p)
  }

  let pending = false
  const render = () => {
    pending = false
    if (document.hidden) return
    const s = store.state
    // A live region: rewriting it with the same text can be announced again,
    // so it changes only when the connection state does.
    if (status.dataset.state !== store.status) {
      status.dataset.state = store.status
      status.textContent = statusText(store.status)
      retryBtn.hidden = store.status !== 'offline'
      hud.dataset.stale = String(store.status === 'offline')
    }
    // Until the first frame arrives there is nothing true to show: a dash,
    // never a zero that looks like a measurement.
    if (!s.ready) {
      for (const k of [kNodes, kTorrents, kQps, kBytes]) k.textContent = '—'
      funnel.replaceChildren(h('span', { class: 'label', style: 'grid-column:1/-1' }, 'waiting for the first frame…'))
      for (const r of [sq, sd, sr]) { r.path.setAttribute('d', ''); r.val.textContent = '—' }
      return
    }
    kNodes.textContent = count(s.kpi.nodesAlive)
    kTorrents.textContent = count(s.kpi.torrentsInWindow)
    kQps.textContent = count(s.kpi.queriesPerSec)
    kBytes.textContent = bytes(s.kpi.bytesIndexed)
    const f = s.kpi.funnel
    const max = Math.max(1, f.discovered)
    const ok = f.fetched + f.failed > 0 ? f.fetched / (f.fetched + f.failed) : 0
    const skipped = Math.max(0, f.discovered - f.fetched - f.failed)
    funnel.replaceChildren(
      h('span', { title: DEFS.found }, 'found'), h('i', { style: 'width:100%' }), h('span', { class: 'num' }, count(f.discovered)),
      h('span', { title: DEFS.fetched }, 'fetched'), h('i', { style: `width:${Math.max(1, (f.fetched / max) * 100)}%` }), h('span', { class: 'num' }, count(f.fetched)),
      h('span', { title: DEFS.failed }, 'failed'), h('i', { class: 'fail', style: `width:${Math.max(1, (f.failed / max) * 100)}%` }), h('span', { class: 'num' }, count(f.failed)),
      h('span', { title: DEFS['not fetched'] }, 'not fetched'), h('i', { class: 'skip', style: `width:${Math.max(1, (skipped / max) * 100)}%` }), h('span', { class: 'num' }, count(skipped)),
      h('span', { class: 'label', style: 'grid-column:1/-1' }, `fetch success ${pct(ok)}`))
    const q = s.spark.queries.map(p => p.v), d = s.spark.discovered.map(p => p.v), r = s.spark.responseRate.map(p => p.v)
    sq.path.setAttribute('d', sparkPath(q, 100, 20)); sq.val.textContent = count(q.at(-1) ?? 0)
    sd.path.setAttribute('d', sparkPath(d, 100, 20)); sd.val.textContent = count(d.at(-1) ?? 0)
    sr.path.setAttribute('d', sparkPath(r, 100, 20)); sr.val.textContent = pct(s.kpi.responseRate)
    let added: FeedItem[] = []
    // Pause holds arrivals, but moderation corrections must reach visible rows.
    if (!held() || flushOnce || shownFeedRevision !== store.feedRevision) {
      shownFeedRevision = store.feedRevision
      flushOnce = false
      const visible = filterFeed(s.feed, cat, watch)
      added = renderFeed(list, visible, store.fx.arrivals, ih => { void openDetail(ih) })
      shown = new Set(visible.map(it => it.infohash))
      pill.hidden = true
    } else {
      // Arrivals wait behind the pill, but rows already on screen keep ageing.
      refreshAges(list)
      const waiting = filterFeed(s.feed, cat, watch).reduce((n, it) => n + (shown.has(it.infohash) ? 0 : 1), 0)
      pill.hidden = waiting === 0
      const text = `${waiting} new ↑`
      if (waiting && pill.textContent !== text) pill.textContent = text
    }
    refreshAges(list)
    if (primed) unannounced += added.length
    else if (s.feed.length) primed = true // the initial fill is not news
    const now = Date.now()
    if (unannounced && now - lastAnnounce >= ANNOUNCE_MS) {
      announce.textContent = `${unannounced} new torrent${unannounced === 1 ? '' : 's'} in the feed`
      unannounced = 0
      lastAnnounce = now
    }
  }
  // At most 4 renders per second, however fast frames arrive.
  function schedule() {
    if (!pending && !document.hidden) { pending = true; setTimeout(render, 250) }
  }
  store.subscribe(schedule)
  window.addEventListener('settingschange', () => {
    if (!hud.isConnected || document.hidden) return
    renderAge()
    render()
  })
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) return
    if (Date.now() - snapAt >= 60_000) void loadSnap()
    else renderTabs()
    render()
  })
  render()
  return { setLens: syncLens, hideHint }
}
