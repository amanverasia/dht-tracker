// Fonts are self-hosted (bundled by Vite), so no visitor's IP goes to a font CDN.
import '@fontsource/ibm-plex-mono/400.css'
import '@fontsource/ibm-plex-mono/500.css'
import '@fontsource-variable/source-serif-4/opsz.css'
import './styles.css'
import { mountHud } from './hud/hud'
import { openAbout } from './about'
import { graphHash, isAboutHash, lensFromHash, overlayHash, parseHash, ringHash, statsHash, type Overlay, type Route } from './lenses/route'
import { openDetail } from './hud/detail'
import { lensSwitch, type LensName } from './lenses/switch'
import { mountRing, type RingView } from './lenses/ring'
import { installClientErrorReporting } from './errors'
import { connect, type Connection } from './live'
import { mountShell } from './shell'
import { Store } from './store'
import { getSettings, updateSettings } from './settings'
import { initTheme } from './theme'
import { openOverlay } from './overlays/open'
import { overlayTitle, titleFor } from './title'

initTheme()
installClientErrorReporting()
const app = document.getElementById('app') as HTMLElement
const store = new Store()
// Skip link, then the HUD (inserted before <main> below), then the view.
const { main: lensRoot } = mountShell(app)
const isLab = lensRoot.hasAttribute('data-lab')
const labTitle = document.title

// The view comes from the URL (#ring, #graph, #stats), then the last one used.
function remembered(): LensName {
  try {
    const v = localStorage.getItem('lens')
    if (v === 'graph' || v === 'stats') return v
  } catch { /* default */ }
  return 'ring'
}
const initial: LensName = lensFromHash(location.hash) ?? remembered()
// dht-tracker.esdy.cc/#about opens the About overlay over the remembered view, and
// #t=<infohash> a torrent's details.
const startWithAbout = isAboutHash(location.hash)
const startTorrent = parseHash(location.hash).torrent
const startOverlay = parseHash(location.hash).overlay
const startKey = parseHash(location.hash).key

// The Stats tab, range or search to open with (from the URL), and the
// mounted view itself.
let pendingRoute: Route = parseHash(location.hash)
let statsView: { search(q: string): void; apply(r: Route): void; hash(): string } | undefined
// The ring, which can highlight an infohash (the Ring tools) and says so in the URL.
let ringView: RingView | undefined
let pendingKey: string | undefined = startKey

// The graph lens (cosmos.gl) and the Stats view (Plot, d3, world-atlas) load
// on demand, which keeps them out of the first-load chunk.
let hud: { setLens(n: LensName): void; hideHint(): void } | undefined
let conn: Connection | undefined
let kioskOn = false

function applyKiosk(on: boolean, updateUrl = false) {
  kioskOn = on
  if (on) document.documentElement.dataset.kiosk = 'true'
  else delete document.documentElement.dataset.kiosk
  if (!updateUrl) return
  const cur = lenses.current()
  if (cur === 'ring') history.replaceState(null, '', ringHash(ringView?.key(), on))
  else if (cur === 'graph') history.replaceState(null, '', graphHash(on))
}
// The page title follows the view (and the Stats tab or search), unless a
// torrent's dialog is open: it sets its own and restores this one.
const syncTitle = () => {
  const cur = lenses.current()
  const r = parseHash(location.hash)
  if (isLab && !r.torrent && !r.overlay) document.title = labTitle
  if (!cur || r.torrent || r.overlay) return
  document.title = titleFor(cur, cur === 'stats' && statsView ? parseHash(statsView.hash()) : cur === 'ring' ? { key: ringView?.key() } : {})
}
const lenses = lensSwitch({
  ring: () => {
    const key = pendingKey
    pendingKey = undefined
    // The view reports the infohash the reader looks up, so it goes into the
    // URL (replacing, not adding, history) and can be shared.
    const v = mountRing(lensRoot, store, {
      key,
      onKiosk: () => applyKiosk(!kioskOn, true),
      onKey: k => {
        if (k || kioskOn) history.replaceState(null, '', ringHash(k, kioskOn))
        else if (parseHash(location.hash).key || parseHash(location.hash).kiosk) history.replaceState(null, '', '#ring')
        syncTitle()
      },
    })
    ringView = v
    syncTitle()
    return { destroy() { ringView = undefined; v.destroy() } }
  },
  graph: switchTo => import('./lenses/graph').then(m => m.mountGraph(lensRoot, store, {
    onRing: () => switchTo('ring'),
    onKiosk: () => applyKiosk(!kioskOn, true),
  })),
  stats: () => import('./views/stats').then(m => {
    const r = pendingRoute
    pendingRoute = {}
    // The view reports the reader's tab, range and search changes; they go
    // into the URL so it can be shared, reloaded and stepped back through.
    const v = m.mountStats(lensRoot, {
      section: r.section, range: r.range, at: r.at, query: r.query, category: r.category,
      ext: r.ext, minSize: r.minSize, maxSize: r.maxSize, scraped: r.scraped, focus: landed,
      onNavigate: (hash, mode) => {
        if (hash !== location.hash) {
          if (mode === 'push') history.pushState(null, '', hash)
          else history.replaceState(null, '', hash)
        }
        syncTitle()
      },
    })
    statsView = v
    syncTitle()
    return { destroy() { statsView = undefined; v.destroy() } }
  }),
}, name => {
  document.documentElement.dataset.lens = name
  hud?.setLens(name)
  try { localStorage.setItem('lens', name) } catch { /* ignore */ }
  const at = parseHash(location.hash)
  if (!at.torrent && !at.overlay) document.title = titleFor(name, name === 'stats' ? pendingRoute : {})
  // Keep the URL in step with changes made without it (e.g. the graph's
  // "Back to the ring"), without adding a history entry. A bare landing on
  // the ring keeps a clean URL.
  if (isAboutHash(location.hash) || at.torrent || at.overlay) return
  const inURL = lensFromHash(location.hash)
  if (inURL !== name && !(location.hash === '' && name === 'ring')) history.replaceState(null, '', `#${name}`)
  if (name === 'stats') applyKiosk(false)
})

// Choosing a view goes through the URL, so the back button moves between views.
const go = (name: LensName) => {
  if (isLab) location.assign(`/#${name}`)
  else if (lensFromHash(location.hash) === name || (location.hash === '' && name === lenses.current())) void lenses.switchTo(name)
  else location.hash = name
}
// The URL shows #about while the overlay is open; closing it puts the
// view's own hash back (or the bare URL on the ring), without new history.
const viewURL = () => {
  if (isLab) return location.pathname + location.search
  const cur = lenses.current() ?? initial
  if (cur === 'stats' && statsView) return statsView.hash()
  if (cur === 'ring') return (ringView?.key() || kioskOn) ? ringHash(ringView?.key(), kioskOn) : location.pathname + location.search
  if (cur === 'graph') return graphHash(kioskOn)
  return `#${cur}`
}
const showAbout = () => {
  hud?.hideHint()
  if (!isAboutHash(location.hash)) history.replaceState(null, '', '#about')
  openAbout(() => { if (isAboutHash(location.hash)) history.replaceState(null, '', viewURL()) })
}

// showOverlay opens the node page, glossary or a network's panel. Opened by
// following a link it leaves a history entry, which closing steps back over;
// opened by a deep link (the page loaded on it) closing puts the view's own
// URL back without adding history, as About does.
let activeOverlay: string | undefined

const showOverlay = (o: Overlay, deepLink: boolean) => {
  const hash = overlayHash(o)
  if (isLab && o.kind === 'tour') {
    location.replace('/' + hash)
    return
  }
  const own = hash.toLowerCase()
  if (activeOverlay === own) return
  activeOverlay = own
  hud?.hideHint()
  const restore = viewURL()
  const pushed = !deepLink
  document.title = overlayTitle(o)
  void openOverlay(o, {
    store,
    onClose: () => {
      if (activeOverlay === own) activeOverlay = undefined
      if (location.hash.toLowerCase() === own || (o.kind === 'compare' && parseHash(location.hash).overlay?.kind === 'compare')) {
        if (pushed) history.back()
        else history.replaceState(null, '', restore)
      }
      syncTitle()
    },
  }).catch(() => {
    if (activeOverlay === own) activeOverlay = undefined
    history.replaceState(null, '', restore)
    syncTitle()
  })
}

// Back to the bare URL (where the visit started) means the ring. A Stats
// URL (tab, range, search) goes to the Stats view, which follows it without
// remounting; #t=<infohash> opens that torrent over the current view.
const followURL = () => {
  if (isAboutHash(location.hash)) { activeOverlay = undefined; showAbout(); return }
  const route = parseHash(location.hash)
  if (route.torrent) { activeOverlay = undefined; hud?.hideHint(); void openDetail(route.torrent, { restoreURL: viewURL(), deepLink: true }); return }
  if (route.overlay) { showOverlay(route.overlay, false); return }
  activeOverlay = undefined
  if (isLab) {
    if (route.lens) location.replace('/' + location.hash)
    return
  }
  const lens = route.lens ?? 'ring'
  applyKiosk(Boolean((lens === 'ring' || lens === 'graph') && route.kiosk))
  if (lens === 'ring') {
    if (lenses.current() === 'ring' && ringView) ringView.apply(route.key)
    else pendingKey = route.key
  }
  if (lens === 'stats') {
    if (lenses.current() === 'stats' && statsView) { statsView.apply(route); syncTitle() }
    else pendingRoute = route
  }
  void lenses.switchTo(lens)
}
// Back and Forward over entries made with pushState (Stats tabs and
// searches) fire popstate, and browsers may also fire hashchange for the
// same step: follow the URL once per navigation.
let following = false
const onNavigate = () => {
  if (following) return
  following = true
  setTimeout(() => { following = false; followURL() }, 0)
}
window.addEventListener('hashchange', onNavigate)
window.addEventListener('popstate', onNavigate)
// The view a visit lands on leaves focus alone, so Tab starts at the top
// bar; views switched to later take focus.
let landed = false
if (!isLab) {
  applyKiosk(Boolean((initial === 'ring' || initial === 'graph') && pendingRoute.kiosk))
  document.documentElement.dataset.lens = initial
  void lenses.switchTo(initial).then(() => { landed = true })
}

function openPalette() {
  void import('./overlays/palette').then(m => m.show({
    onKiosk: () => {
      const cur = lenses.current()
      if (cur !== 'ring' && cur !== 'graph') location.hash = '#ring&kiosk=1'
      else applyKiosk(!kioskOn, true)
    },
  }))
}

function isEditable(t: EventTarget | null): boolean {
  if (!(t instanceof HTMLElement)) return false
  return t.isContentEditable || t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT'
}

window.addEventListener('keydown', e => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openPalette()
    return
  }
  if (e.key === 'Escape' && kioskOn && !document.querySelector('dialog')) {
    applyKiosk(false, true)
    return
  }
  if (e.metaKey || e.ctrlKey || e.altKey || isEditable(e.target) || document.querySelector('dialog')) return
  if (e.key === ',' ) {
    e.preventDefault()
    location.hash = '#settings'
    return
  }
  if (e.key === '`') {
    e.preventDefault()
    location.hash = '#terminal'
    return
  }
  if (e.key === 'f' || e.key === 'F') {
    const cur = lenses.current()
    if (cur === 'ring' || cur === 'graph') {
      e.preventDefault()
      applyKiosk(!kioskOn, true)
    }
  }
})

const kioskExit = document.createElement('button')
kioskExit.type = 'button'
kioskExit.className = 'kiosk-exit'
kioskExit.textContent = 'Exit kiosk (Esc)'
kioskExit.addEventListener('click', () => applyKiosk(false, true))
app.append(kioskExit)

hud = mountHud(app, store, {
  lens: () => lenses.current() ?? initial,
  simulation: isLab,
  onLens: go,
  onSearch: q => {
    if (isLab) location.assign('/' + statsHash({ query: q }))
    else if (lenses.current() === 'stats' && statsView) statsView.search(q)
    else location.hash = statsHash({ query: q })
  },
  onAbout: showAbout,
  onSettings: () => { location.hash = '#settings' },
  onTerminal: () => { location.hash = '#terminal' },
  onPalette: openPalette,
  onRetry: () => conn?.retry(),
  before: lensRoot,
})
if (startWithAbout) showAbout()
else if (startOverlay) showOverlay(startOverlay, true)
else if (startTorrent) void openDetail(startTorrent, { restoreURL: viewURL(), deepLink: true })
else if (isLab && pendingRoute.lens) followURL()

// Lazy-load the 4-channel ink-drum seismograph strip only when enabled in Settings.
let seismo: { destroy(): void } | undefined
let seismoBusy = false
const syncSeismograph = () => {
  const want = getSettings().seismograph
  if (want && !seismo && !seismoBusy) {
    seismoBusy = true
    void import('./hud/seismograph').then(m => {
      seismoBusy = false
      if (!getSettings().seismograph || seismo) return
      seismo = m.mountSeismograph(app, store, { onClose: () => updateSettings({ seismograph: false }) })
    }).catch(() => { seismoBusy = false })
  } else if (!want && seismo) {
    seismo.destroy()
    seismo = undefined
  }
}
if (!isLab) {
  window.addEventListener('settingschange', syncSeismograph)
  syncSeismograph()
  conn = connect(store, { wsUrl: `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`, pollUrl: '/api/live?lite=1' })
}
