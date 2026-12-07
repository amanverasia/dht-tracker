import { h } from '../dom'
import { overlayHash, parseHash, ringHash, statsHash, type Route } from '../lenses/route'
import { parseKey } from '../lenses/keyspace'

interface Action {
  title: string
  hint: string
  run: () => void
}

function countryName(code: string): string {
  try {
    return new Intl.DisplayNames(['en'], { type: 'region' }).of(code.toUpperCase()) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

const STATIC_ACTIONS: { title: string; hint: string; keywords: string; href: string }[] = [
  { title: 'The Ring (keyspace)', hint: '#ring', keywords: 'ring keyspace live circle', href: '#ring' },
  { title: 'Peer Graph', hint: '#graph', keywords: 'graph network topology webgl', href: '#graph' },
  { title: 'Stats · Network overview', hint: '#stats', keywords: 'stats map countries networks clients', href: '#stats' },
  { title: 'Stats · Protocol & Ecosystem', hint: '#stats/protocol', keywords: 'protocol bep42 bep51 referrals latency churn compliance', href: '#stats/protocol' },
  { title: 'Stats · Torrents & Swarms', hint: '#stats/torrents', keywords: 'torrents swarms extensions scripts health scatter', href: '#stats/torrents' },
  { title: 'Stats · Trends & Macro Archive', hint: '#stats/trends', keywords: 'trends archive rising words 30d 90d 1y', href: '#stats/trends' },
  { title: 'Stats · Leaderboards', hint: '#stats/boards', keywords: 'boards top swarms largest', href: '#stats/boards' },
  { title: 'Stats · Crawler vitals', hint: '#stats/crawler', keywords: 'crawler vitals memory cpu queue', href: '#stats/crawler' },
  { title: 'About this node', hint: '#node', keywords: 'node politeness buckets drops', href: '#node' },
  { title: 'Public API, Feeds & Badges', hint: '#api', keywords: 'api feeds rss json badge svg embed curl', href: '#api' },
  { title: 'Observatory Terminal (CLI)', hint: '#terminal (`)', keywords: 'terminal cli curl ascii braille map live seismo', href: '#terminal' },
  { title: 'Settings (Themes, Overlays, Sound, Time)', hint: '#settings (,)', keywords: 'settings theme lcd vt320 phosphor blueprint terminator sound time', href: '#settings' },
  { title: 'KRPC Wire Teletype', hint: '#wire', keywords: 'wire krpc bencode packets stream', href: '#wire' },
  { title: 'DHT Broadsheet (Printable Edition)', hint: '#almanac', keywords: 'almanac broadsheet newspaper print pdf', href: '#almanac' },
  { title: 'Compare Countries or Networks', hint: '#compare=DE,US', keywords: 'compare head to head country asn vs', href: '#compare=DE,US' },
  { title: 'Guided Tours (60s Walkthrough)', hint: '#tour', keywords: 'tour guided walkthrough demo', href: '#tour' },
  { title: 'Learn · Kademlia Simulator', hint: '#learn/simulator', keywords: 'learn simulator kademlia xor bep', href: '#learn/simulator' },
  { title: 'Learn · Glossary', hint: '#learn', keywords: 'learn glossary help docs', href: '#learn' },
  { title: 'About Estudely DHT Tracker', hint: '#about', keywords: 'about privacy shortcuts faq', href: '#about' },
]

export function buildActions(rawQuery: string, hooks: { onKiosk?: () => void; onNavigate?: (hash: string) => void }): Action[] {
  const q = rawQuery.trim()
  const nav = hooks.onNavigate ?? ((hash: string) => { location.hash = hash })
  const out: Action[] = []

  const ih = parseKey(q)
  if (ih) {
    const short = ih.slice(0, 12) + '…'
    out.push({ title: `Inspect torrent ${short}`, hint: `#t=${ih.slice(0, 8)}…`, run: () => nav(`#t=${ih}`) })
    out.push({ title: `Place ${short} on ring`, hint: 'Keyspace slice', run: () => nav(ringHash(ih)) })
  }

  const asMatch = /^as\s*(\d{1,10})$/i.exec(q)
  if (asMatch?.[1]) {
    const key = `AS${asMatch[1]}`
    out.push({ title: `Inspect network ${key}`, hint: overlayHash({ kind: 'as', id: key }), run: () => nav(overlayHash({ kind: 'as', id: key })) })
  }

  if (/^[a-z]{2}$/i.test(q)) {
    const code = q.toUpperCase()
    out.push({
      title: `Explore country ${countryName(code)} (${code})`,
      hint: `#country=${code}`,
      run: () => nav(overlayHash({ kind: 'country', code })),
    })
  }

  const cmpMatch = /^([a-z]{2}|as\d{1,10})\s+(?:vs|versus|,)\s+([a-z]{2}|as\d{1,10})$/i.exec(q)
  if (cmpMatch?.[1] && cmpMatch[2]) {
    const a = cmpMatch[1].toUpperCase()
    const b = cmpMatch[2].toUpperCase()
    out.push({ title: `Compare ${a} vs ${b}`, hint: `#compare=${a},${b}`, run: () => nav(overlayHash({ kind: 'compare', a, b })) })
  }

  if (hooks.onKiosk && (!q || 'kiosk fullscreen ambient'.includes(q.toLowerCase()))) {
    out.push({ title: 'Toggle Kiosk mode', hint: 'Shortcut: f', run: () => hooks.onKiosk?.() })
  }

  const low = q.toLowerCase()
  for (const item of STATIC_ACTIONS) {
    if (!low || item.title.toLowerCase().includes(low) || item.keywords.includes(low) || item.hint.includes(low)) {
      out.push({ title: item.title, hint: item.hint, run: () => nav(item.href) })
    }
  }

  if (q.length >= 2 && !ih) {
    const targetRoute: Route = { query: q }
    out.push({
      title: `Search torrents for “${q}”`,
      hint: statsHash(targetRoute),
      run: () => nav(statsHash({ query: q })),
    })
  }
  return out.slice(0, 12)
}

let openDlg: HTMLDialogElement | null = null

export function show(hooks: { onKiosk?: () => void; onNavigate?: (hash: string) => void } = {}) {
  if (openDlg?.isConnected) {
    openDlg.remove()
    openDlg = null
    return
  }
  const prev = document.activeElement as HTMLElement | null
  const input = h('input', {
    type: 'search',
    class: 'palette-input',
    placeholder: 'Jump to view, AS24940, DE, infohash, or search…',
    'aria-label': 'Command palette query',
  }) as HTMLInputElement
  const list = h('ul', { class: 'palette-list', role: 'listbox' })
  const closeBtn = h('button', { type: 'button', class: 'close', 'aria-label': 'Close palette' }, '✕')
  const dlg = h('dialog', { class: 'about palette', 'aria-label': 'Quick command palette' },
    h('div', { class: 'palette-head' }, input, closeBtn),
    list,
    h('p', { class: 'label palette-foot' }, '↑↓ select · Enter open · Esc close'),
  ) as HTMLDialogElement
  openDlg = dlg

  let actions: Action[] = []
  let active = 0
  const close = () => {
    if (!dlg.isConnected) return
    if (typeof dlg.close === 'function' && dlg.open) { try { dlg.close() } catch { /* ignore */ } }
    dlg.remove()
    if (openDlg === dlg) openDlg = null
    if (prev?.isConnected) prev.focus()
  }

  const renderList = () => {
    actions = buildActions(input.value, hooks)
    if (active >= actions.length) active = Math.max(0, actions.length - 1)
    list.replaceChildren(...actions.map((a, i) => {
      const btn = h('button', { type: 'button', class: i === active ? 'palette-item active' : 'palette-item', role: 'option', 'aria-selected': String(i === active) },
        h('span', {}, a.title),
        h('span', { class: 'label' }, a.hint),
      )
      btn.addEventListener('click', () => { close(); a.run() })
      return h('li', {}, btn)
    }))
  }

  input.addEventListener('input', () => { active = 0; renderList() })
  input.addEventListener('keydown', e => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (actions.length) { active = (active + 1) % actions.length; renderList() }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (actions.length) { active = (active - 1 + actions.length) % actions.length; renderList() }
    } else if (e.key === 'Enter') {
      e.preventDefault()
      const picked = actions[active]
      if (picked) { close(); picked.run() }
    }
  })

  const onNav = () => { if (parseHash(location.hash)) close() }
  window.addEventListener('hashchange', onNav, { once: true })
  closeBtn.addEventListener('click', close)
  dlg.addEventListener('cancel', e => { e.preventDefault(); close() })
  dlg.addEventListener('click', e => { if (e.target === dlg) close() })

  renderList()
  document.body.append(dlg)
  if (typeof dlg.showModal === 'function') { try { dlg.showModal() } catch { dlg.setAttribute('open', '') } } else dlg.setAttribute('open', '')
  input.focus()
}
