import { ApiError, getTorrent, reportTorrent, type ReportReason } from '../api'
import { h, onBackdropClick } from '../dom'
import { SWARM_UNKNOWN, ago, bytes, duration, magnet, plural, swarmUnknown } from '../format'
import { helpLink } from '../help'
import { ringHash, torrentHash } from '../lenses/route'
import type { File, Torrent } from '../types'
import { renderFileTree } from './filetree'

const COPY_RESET_MS = 2000
const MAX_FILES = 200
const MAX_MATCHES = 300

// copyButton copies text to the clipboard and says whether that worked,
// then goes back to its label.
export function copyButton(label: string, text: () => string): HTMLButtonElement {
  const b: HTMLButtonElement = h('button', {}, label)
  let reset: ReturnType<typeof setTimeout> | undefined
  const say = (msg: string) => {
    b.textContent = msg
    clearTimeout(reset)
    reset = setTimeout(() => { b.textContent = label }, COPY_RESET_MS)
  }
  b.addEventListener('click', () => {
    let write: Promise<void>
    try { write = navigator.clipboard ? navigator.clipboard.writeText(text()) : Promise.reject(new Error('no clipboard')) } catch (e) { write = Promise.reject(e) }
    write.then(() => say('copied'), () => say('copy failed'))
  })
  return b
}

// linkTo is an absolute link to a place in the app (a URL hash).
export const linkTo = (hash: string) => location.origin + location.pathname + location.search + hash

// openDetail shows a modal with one torrent's details. All torrent-derived
// strings go through h() as text nodes. While it is open the URL is
// #t=<infohash>, so it can be shared or reloaded. Opened by a click it adds a
// history entry, so Back closes it and ✕ steps back over it; opened from a
// link (deepLink: the URL already is #t=...) it adds none, and closing puts
// back the URL from before (or restoreURL) without adding history, as the
// About overlay does.
let dialogs = 0

export async function openDetail(ih: string, opts: { restoreURL?: string; deepLink?: boolean } = {}) {
  const own = torrentHash(ih)
  const back = opts.restoreURL ?? location.pathname + location.search + location.hash
  const prevTitle = document.title
  let pushed = false
  if (location.hash !== own) {
    if (opts.deepLink) history.replaceState(null, '', own)
    else { history.pushState(null, '', own); pushed = true }
  }
  // A sticky header holds the title and the close button, so closing never
  // needs a scroll past the file list. Until the torrent loads, the dialog
  // is busy and has a generic name; then the torrent's name labels it and
  // takes focus, so screen readers announce it.
  const titleId = `detail-title-${++dialogs}`
  const title = h('h2', { id: titleId, tabindex: -1 }, 'Torrent details')
  const dlg = h('dialog', { class: 'detail', 'aria-label': 'Torrent details' })
  const head = h('div', { class: 'detail-head' }, title,
    h('button', { class: 'close', 'aria-label': 'Close', onclick: () => dlg.close() }, '✕'))
  const body = h('div', {})
  dlg.append(head, body)
  document.body.append(dlg)
  // Navigating off #t=<infohash> (Back, Forward, a link) closes the dialog.
  const onNavigate = () => { if (location.hash !== own && dlg.open) dlg.close() }
  window.addEventListener('hashchange', onNavigate)
  window.addEventListener('popstate', onNavigate)
  dlg.addEventListener('close', () => {
    window.removeEventListener('hashchange', onNavigate)
    window.removeEventListener('popstate', onNavigate)
    dlg.remove()
    document.title = prevTitle
    if (location.hash === own) {
      if (pushed) history.back()
      else history.replaceState(null, '', back)
    }
  })
  onBackdropClick(dlg, () => dlg.close())
  dlg.showModal()

  const settle = (name: string) => {
    title.textContent = name
    dlg.removeAttribute('aria-busy')
    dlg.removeAttribute('aria-label')
    dlg.setAttribute('aria-labelledby', titleId)
    title.focus()
  }
  const load = async () => {
    dlg.setAttribute('aria-busy', 'true')
    body.replaceChildren(h('p', {}, 'Loading…'))
    try {
      const t = await getTorrent(ih)
      if (!dlg.isConnected) return
      const link = magnet(t.infohash, t.name, !!t.masked)
      const files = t.fileList ?? []
      body.replaceChildren(
        h('p', { class: 'label' }, `${t.category} · ${bytes(t.size)} · ${plural(t.files, 'file')} · `, swarmText(t)),
        h('p', { class: 'label' }, `first seen ${ago(t.firstSeen)} · last seen ${ago(t.lastSeen)}`),
        lifecycle(t),
        h('p', { class: 'infohash' }, 'infohash ', h('code', {}, t.infohash)),
        t.masked ? h('p', {}, 'The title and file list are hidden because this torrent was classified as adult content or hidden by the operator.')
          : fileSection(files, t.files),
        h('p', { class: 'actions' }, h('a', { href: link }, 'open magnet link'), ' ',
          h('a', { href: ringHash(t.infohash), class: 'action-link' }, 'place on ring'), ' ',
          copyButton('copy magnet', () => link), ' ', copyButton('copy infohash', () => t.infohash), ' ',
          copyButton('copy link', () => linkTo(own))),
        reportRow(t.infohash),
      )
      settle(t.masked ? 'Adult content' : t.name)
      document.title = `${t.masked ? 'Adult content' : t.name} · Estudely DHT Tracker`
    } catch (e) {
      if (!dlg.isConnected) return
      if (e instanceof ApiError && e.status === 404) {
        body.replaceChildren(h('p', {}, 'That torrent is no longer in the 48-hour window.'))
      } else {
        body.replaceChildren(h('p', {}, 'Could not load details. Check your connection and try again.'),
          h('p', {}, h('button', { onclick: () => { void load() } }, 'retry')))
      }
      settle('Torrent details')
    }
  }
  await load()
}

// WINDOW_SECS is the span the site keeps torrents for: the lifecycle bar's scale.
const WINDOW_SECS = 48 * 3600

// lifecycle draws a torrent's first-seen to last-seen span on the 48-hour
// window, with how long it was active and what its swarm looked like. It uses
// only what the torrent record already holds (no extra DHT lookups).
export function lifecycle(t: Torrent, nowMs: number = Date.now()): HTMLElement {
  const now = nowMs / 1000
  const pos = (sec: number) => Math.min(100, Math.max(0, (1 - (now - sec) / WINDOW_SECS) * 100))
  const left = pos(t.firstSeen)
  const width = Math.max(1.5, pos(Math.max(t.lastSeen, t.firstSeen)) - left)
  const active = Math.max(0, t.lastSeen - t.firstSeen)
  const text = `First seen ${ago(t.firstSeen, nowMs)}, last seen ${ago(t.lastSeen, nowMs)}: active for ${active < 60 ? 'under a minute' : duration(active)}.`
  return h('div', { class: 'lifecycle' },
    h('div', { class: 'life-track', role: 'img', 'aria-label': text },
      h('span', { class: 'life-span', style: `left:${left.toFixed(2)}%;width:${width.toFixed(2)}%` })),
    h('div', { class: 'life-scale label', 'aria-hidden': 'true' }, h('span', {}, '48h ago'), h('span', {}, 'now')),
    h('p', { class: 'label' }, `Active for ${active < 60 ? 'under a minute' : duration(active)} · ${swarmUnknown(t) ? 'swarm size unknown' : `swarm ${plural(t.seeders, 'seeder')} / ${plural(t.leechers, 'leecher')}`} `, helpLink('lifecycle', 'how long torrents stay active')))
}

// swarmText says how many seeders and leechers the DHT scrape found, or that
// no scrape has answered yet.
function swarmText(t: Torrent): HTMLElement {
  if (swarmUnknown(t)) return h('span', { title: SWARM_UNKNOWN }, '— seeders / — leechers (swarm size unknown)')
  return h('span', {}, `${plural(t.seeders, 'seeder')} / ${plural(t.leechers, 'leecher')} (DHT estimate)`)
}

// fileSection lists a torrent's files. Without a query it shows the first
// MAX_FILES; with one it searches every file the API returned (case-insensitive
// substring), entirely in the browser. Paths are untrusted and only become
// text nodes. Files the server did not store (total > files.length) are
// counted separately, since no query can find them.
function fileSection(files: File[], total: number): HTMLElement {
  const list = h('ol', { class: 'files' })
  const treeBox = h('div', { hidden: true })
  const note = h('p', { class: 'label', role: 'status' })
  const row = (f: File) => h('li', {}, `${f.path} — ${bytes(f.size)}`)
  const hasFolders = files.some(f => f.path.includes('/'))
  let mode: 'list' | 'folders' = 'list'
  let curQuery = ''
  const unstored = Math.max(0, total - files.length)
  const unstoredText = `${unstored} more ${unstored === 1 ? 'file' : 'files'} not stored` // exact, not abbreviated
  const unstoredNote = unstored ? ` · ${unstoredText}` : ''
  const draw = (query: string) => {
    curQuery = query
    const q = query.trim().toLowerCase()
    const hits = q ? files.filter(f => f.path.toLowerCase().includes(q)) : files
    list.hidden = mode === 'folders'
    treeBox.hidden = mode !== 'folders'
    if (mode === 'folders') {
      treeBox.replaceChildren(hits.length ? renderFileTree(hits.slice(0, MAX_MATCHES)) : h('p', { class: 'label' }, 'No file paths match.'))
      note.textContent = q
        ? `${hits.length ? plural(Math.min(hits.length, MAX_MATCHES), 'match', 'matches') : 'No matches'}${unstoredNote}`
        : (unstored ? `…and ${unstoredText}` : '')
      return
    }
    if (!q) {
      const more = Math.max(0, files.length - MAX_FILES)
      list.replaceChildren(...files.slice(0, MAX_FILES).map(row))
      const parts = [more ? `…and ${plural(more, 'more file', 'more files')}` : '', unstored ? `…and ${unstoredText}` : ''].filter(Boolean)
      note.textContent = parts.join(' · ')
      return
    }
    list.replaceChildren(...hits.slice(0, MAX_MATCHES).map(row))
    note.textContent = !hits.length ? 'No file paths match.'
      : hits.length > MAX_MATCHES ? `Showing the first ${MAX_MATCHES} of ${hits.length} matches${unstoredNote}`
        : `${plural(hits.length, 'match', 'matches')}${unstoredNote}`
  }
  draw('')
  if (!files.length) return h('div', {}, list, note)
  const input: HTMLInputElement = h('input', { type: 'search', 'aria-label': 'Filter file paths', placeholder: 'Filter file paths' })
  input.addEventListener('input', () => draw(input.value))
  let bar: HTMLElement | null = null
  if (hasFolders) {
    const listBtn = h('button', { type: 'button', 'aria-pressed': 'true' }, 'List')
    const treeBtn = h('button', { type: 'button', 'aria-pressed': 'false' }, 'Folders')
    const setMode = (m: 'list' | 'folders') => {
      mode = m
      listBtn.setAttribute('aria-pressed', String(m === 'list'))
      treeBtn.setAttribute('aria-pressed', String(m === 'folders'))
      draw(curQuery)
    }
    listBtn.addEventListener('click', () => setMode('list'))
    treeBtn.addEventListener('click', () => setMode('folders'))
    bar = h('div', { class: 'file-view-bar' }, input, listBtn, treeBtn)
  }
  return h('div', {}, bar ?? input, list, treeBox, note)
}

const reasons: [ReportReason, string][] = [['abuse', 'child abuse'], ['adult', 'adult, not hidden'], ['other', 'other']]

// reportRow lets a visitor flag this torrent for the operator, who can hide
// or drop it without a redeploy. A report can be an abuse allegation, so the
// first click only asks to confirm that reason by name; the second sends it.
// Only the infohash and the reason are sent.
function reportRow(ih: string): HTMLParagraphElement {
  const row = h('p', { class: 'label report' })
  const choose = (refocus: boolean) => {
    const buttons = reasons.map(([reason, label]) => h('button', { onclick: () => confirm(reason, label) }, label))
    row.replaceChildren('Report this torrent: ', ...buttons.flatMap(b => [b, ' ']))
    if (refocus) buttons[0]?.focus()
  }
  const confirm = (reason: ReportReason, label: string) => {
    const yes: HTMLButtonElement = h('button', { onclick: () => send(reason) }, `confirm report: ${label}`)
    row.replaceChildren(`Report this torrent as “${label}”? `, yes, ' ', h('button', { onclick: () => choose(true) }, 'cancel'))
    yes.focus()
  }
  const send = (reason: ReportReason) => {
    row.replaceChildren('Sending…')
    reportTorrent(ih, reason)
      .then(() => row.replaceChildren('Reported. Thank you; the operator will review it.'))
      .catch(() => row.replaceChildren('The report could not be sent. Please try again in a minute.'))
  }
  choose(false)
  return row
}
