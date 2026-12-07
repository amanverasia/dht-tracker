import { h } from '../dom'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import { getSettings } from '../settings'

export interface CommandSpec {
  path: string
  stream?: boolean
  curl: string
  local?: 'clear' | 'help'
  error?: string
}

const MAX_BUF = 40_000
const QUICK = [
  'status', 'map', 'ring', 'help', 'oneline', 'top', 'recent',
  'country DE', 'compare DE US', 'hash hello world', 'wire', 'seismo', 'metrics',
]

export function commandToEndpoint(raw: string, origin = 'https://dht-tracker.esdy.cc'): CommandSpec {
  const clean = raw.trim()
  if (!clean || /^status|dashboard$/i.test(clean)) {
    return { path: '/txt?plain=1&width=84', curl: `curl -sS "${origin}/txt"` }
  }
  if (/^clear$/i.test(clean)) return { path: '', curl: '', local: 'clear' }
  if (/^(help|\?)$/i.test(clean)) return { path: '/help?plain=1', curl: `curl -sS "${origin}/help"` }
  if (/^map$/i.test(clean)) return { path: '/map?plain=1', curl: `curl -sS "${origin}/map"` }
  if (/^ring$/i.test(clean)) return { path: '/ring?plain=1', curl: `curl -sS "${origin}/ring"` }
  if (/^oneline$/i.test(clean)) return { path: '/oneline?plain=1', curl: `curl -sS "${origin}/oneline"` }
  if (/^metrics(\.txt)?$/i.test(clean)) return { path: '/metrics.txt', curl: `curl -sS "${origin}/metrics.txt"` }
  if (/^top$/i.test(clean)) return { path: '/top?plain=1', curl: `curl -sS "${origin}/top"` }
  if (/^live$/i.test(clean)) return { path: '/live?plain=1', stream: true, curl: `curl -N "${origin}/live"` }
  if (/^seismo$/i.test(clean)) return { path: '/seismo?plain=1', stream: true, curl: `curl -N "${origin}/seismo"` }
  if (/^wire(?:\s+--force)?$/i.test(clean)) {
    return { path: '/wire?plain=1', stream: true, curl: `curl -N "${origin}/wire"` }
  }

  const recentM = /^recent(?:\s+([a-z0-9_-]{1,24}))?$/i.exec(clean)
  if (recentM) {
    const cat = recentM[1] ? recentM[1].toLowerCase() : ''
    const q = cat ? `?plain=1&cat=${encodeURIComponent(cat)}` : '?plain=1'
    const c = cat ? `?cat=${encodeURIComponent(cat)}` : ''
    return { path: `/recent${q}`, curl: `curl -sS "${origin}/recent${c}"` }
  }

  const countryM = /^(?:country\s+)?([a-z]{2})$/i.exec(clean)
  if (countryM?.[1]) {
    const cc = countryM[1].toUpperCase()
    return { path: `/country/${cc}?plain=1`, curl: `curl -sS "${origin}/country/${cc}"` }
  }

  const asM = /^(?:as\s+|as)(\d{1,10})$/i.exec(clean)
  if (asM?.[1]) {
    const asn = `AS${asM[1]}`
    return { path: `/as/${asn}?plain=1`, curl: `curl -sS "${origin}/as/${asn}"` }
  }

  const cmpM = /^compare\s+([^\s/]+)\s+(?:(?:vs|and)\s+)?([^\s/]+)$/i.exec(clean)
  if (cmpM?.[1] && cmpM[2]) {
    const a = encodeURIComponent(cmpM[1])
    const b = encodeURIComponent(cmpM[2])
    return { path: `/compare/${a}/${b}?plain=1`, curl: `curl -sS "${origin}/compare/${a}/${b}"` }
  }

  const hashM = /^hash\s+(.+)$/i.exec(clean)
  if (hashM?.[1]) {
    const enc = encodeURIComponent(hashM[1].trim())
    return { path: `/hash/${enc}?plain=1`, curl: `curl -sS "${origin}/hash/${enc}"` }
  }

  const keyM = /^(?:key\s+)?([0-9a-f]{40})$/i.exec(clean)
  if (keyM?.[1]) {
    const hex = keyM[1].toLowerCase()
    return { path: `/key/${hex}?plain=1`, curl: `curl -sS "${origin}/key/${hex}"` }
  }

  const searchM = /^(?:search|find)\s+(.+)$/i.exec(clean)
  if (searchM?.[1]) {
    const enc = encodeURIComponent(searchM[1].trim())
    return { path: `/search/${enc}?plain=1`, curl: `curl -sS "${origin}/search/${enc}"` }
  }

  return {
    path: '',
    curl: `curl -sS "${origin}/help"`,
    local: 'help',
    error: `Unknown command “${clean}”. Try status, map, ring, help, country DE, compare DE US, hash <phrase>, search <query>, wire, seismo, live, metrics.`,
  }
}

export function show(initialCmd: string | undefined, hooks: { onClose: () => void }) {
  const origin = location.origin && location.origin !== 'null' ? location.origin : 'https://dht-tracker.esdy.cc'
  const panel = openPanel({
    id: 'terminal',
    title: 'Observatory Terminal',
    isOwn: hash => parseHash(hash).overlay?.kind === 'terminal',
    onClose: hooks.onClose,
  })
  panel.dialog.classList.add('terminal-dialog')

  let ctrl: AbortController | null = null
  const history: string[] = []
  let histIdx = -1
  let lastCurl = `curl -sS "${origin}/txt"`

  const stopBtn = h('button', { type: 'button', class: 'btn-inline', hidden: true }, '■ Stop')
  const clearBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Clear')
  const copyBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Copy curl')
  const input = h('input', {
    type: 'text',
    class: 'term-input',
    placeholder: 'status, map, ring, country DE, compare DE US, hash hello, wire…',
    'aria-label': 'Terminal command',
    autocomplete: 'off',
    spellcheck: false,
  }) as HTMLInputElement
  const runBtn = h('button', { type: 'submit', class: 'btn-inline' }, 'Run')
  const form = h('form', { class: 'term-form' },
    h('span', { class: 'term-prompt', 'aria-hidden': 'true' }, '$'),
    input, runBtn, stopBtn, clearBtn, copyBtn,
  )
  const statusEl = h('div', { class: 'label term-status', role: 'status' }, `curl target: ${lastCurl}`)
  const out = h('pre', { class: 'term-out', 'aria-live': 'polite' }, 'Booting telemetry shell…')

  const cancelStream = () => {
    ctrl?.abort()
    ctrl = null
    stopBtn.hidden = true
  }

  const origClose = panel.close.bind(panel)
  panel.close = () => {
    cancelStream()
    origClose()
  }

  const chips = h('div', { class: 'term-chips', role: 'group', 'aria-label': 'Quick terminal commands' },
    ...QUICK.map(q => {
      const b = h('button', { type: 'button', class: 'btn-inline' }, q)
      b.addEventListener('click', () => { input.value = q; void run(q) })
      return b
    }),
  )

  const appendOut = (chunk: string) => {
    const combined = (out.textContent ?? '') + chunk
    out.textContent = combined.length > MAX_BUF ? combined.slice(-MAX_BUF) : combined
    out.scrollTop = out.scrollHeight
  }

  async function run(raw: string) {
    cancelStream()
    const cmd = raw.trim() || 'status'
    if (history[history.length - 1] !== cmd) history.push(cmd)
    histIdx = history.length

    const spec = commandToEndpoint(cmd, origin)
    if (spec.local === 'clear') {
      out.textContent = ''
      statusEl.textContent = 'Output cleared.'
      return
    }
    lastCurl = spec.curl
    if (spec.error) {
      out.textContent = spec.error
      statusEl.textContent = `Try: ${spec.curl}`
      return
    }
    if (/^wire$/i.test(cmd) && !getSettings().wire) {
      out.textContent = 'KRPC wire teletype is disabled in Settings → Observatory. Enable it there or run `wire --force`.'
      statusEl.textContent = `curl target: ${lastCurl}`
      return
    }

    const myCtrl = new AbortController()
    ctrl = myCtrl
    statusEl.textContent = `> ${spec.curl}`
    out.textContent = `$ ${cmd}\n`

    try {
      const res = await fetch(spec.path, { signal: myCtrl.signal })
      if (!res.ok) {
        out.textContent = `$ ${cmd}\nHTTP ${res.status}: ${await res.text().catch(() => res.statusText)}`
        return
      }
      if (spec.stream && res.body && typeof res.body.getReader === 'function') {
        stopBtn.hidden = false
        const reader = res.body.getReader()
        const dec = new TextDecoder()
        while (!myCtrl.signal.aborted) {
          const { done, value } = await reader.read()
          if (done) break
          if (value) appendOut(dec.decode(value, { stream: true }))
        }
        const tail = dec.decode()
        if (tail) appendOut(tail)
      } else {
        out.textContent = await res.text()
      }
    } catch (e) {
      if ((e as { name?: string }).name === 'AbortError') appendOut('\n^C (stopped)\n')
      else out.textContent = `$ ${cmd}\nRequest failed. Try again in a moment.`
    } finally {
      if (ctrl === myCtrl) {
        ctrl = null
        stopBtn.hidden = true
      }
    }
  }

  form.addEventListener('submit', e => {
    e.preventDefault()
    void run(input.value)
  })
  stopBtn.addEventListener('click', cancelStream)
  clearBtn.addEventListener('click', () => { out.textContent = '' })
  copyBtn.addEventListener('click', () => {
    void navigator.clipboard?.writeText(lastCurl).then(() => {
      copyBtn.textContent = 'Copied'
      setTimeout(() => { if (copyBtn.isConnected) copyBtn.textContent = 'Copy curl' }, 1400)
    }).catch(() => { /* clipboard unavailable */ })
  })

  input.addEventListener('keydown', e => {
    if (e.key === 'ArrowUp' && history.length) {
      e.preventDefault()
      histIdx = Math.max(0, histIdx - 1)
      input.value = history[histIdx] ?? ''
    } else if (e.key === 'ArrowDown' && history.length) {
      e.preventDefault()
      histIdx = Math.min(history.length, histIdx + 1)
      input.value = history[histIdx] ?? ''
    }
  })

  panel.body.replaceChildren(
    h('p', { class: 'label' }, 'Executes against live server terminal endpoints (`?plain=1`) and streams real-time KRPC frames or sparklines.'),
    chips,
    form,
    statusEl,
    out,
  )

  const start = initialCmd?.trim() || 'status'
  input.value = initialCmd?.trim() ?? ''
  void run(start)
}
