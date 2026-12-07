import { getWire } from '../api'
import { h } from '../dom'
import { formatTimestamp } from '../format'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import { getSettings, updateSettings } from '../settings'
import type { WireFrame } from '../types'

const METHODS = ['', 'ping', 'find_node', 'get_peers', 'announce_peer', 'sample_infohashes'] as const

export function show(hooks: { onClose: () => void }) {
  const origin = location.origin && location.origin !== 'null' ? location.origin : 'https://dht-tracker.esdy.cc'
  const panel = openPanel({
    id: 'wire',
    title: 'KRPC Wire Teletype',
    isOwn: hash => parseHash(hash).overlay?.kind === 'wire',
    onClose: hooks.onClose,
  })
  panel.dialog.classList.add('wire-dialog')

  let method = ''
  let paused = false
  let showBencode = true
  let timer: ReturnType<typeof setInterval> | undefined
  let inflight: AbortController | null = null

  const stop = () => {
    clearInterval(timer)
    timer = undefined
    inflight?.abort()
    inflight = null
  }

  const origClose = panel.close.bind(panel)
  const onSettings = () => { if (panel.dialog.isConnected) renderShell() }
  window.addEventListener('settingschange', onSettings)
  panel.close = () => {
    stop()
    window.removeEventListener('settingschange', onSettings)
    origClose()
  }

  const statusEl = h('span', { class: 'label', role: 'status' }, 'Listening…')
  const listEl = h('div', { class: 'wire-list', 'aria-live': 'off' })

  const renderFrames = (frames: WireFrame[]) => {
    if (!panel.dialog.isConnected) return
    if (!frames.length) {
      listEl.replaceChildren(h('p', { class: 'label' }, 'Waiting for matching anonymised KRPC frames…'))
      return
    }
    listEl.replaceChildren(...frames.slice().reverse().map(f => {
      const meta = [f.country || '··', f.client || '', f.bep42 ? 'BEP42' : '', f.bep51 ? 'BEP51' : '', f.rttMs ? `${f.rttMs}ms` : '']
        .filter(Boolean).join(' · ')
      return h('div', { class: 'wire-row' },
        h('div', { class: 'wire-row-head' },
          h('span', { class: `wire-dir ${f.dir === 'in' ? 'in' : 'out'}` }, f.dir.toUpperCase()),
          h('span', { class: 'wire-method' }, f.method),
          h('span', { class: 'num' }, `s${String(f.slice).padStart(3, '0')}→s${String(f.target).padStart(3, '0')}`),
          h('span', { class: 'label' }, `${formatTimestamp(f.at)}${meta ? ` · ${meta}` : ''}`),
        ),
        h('div', { class: 'wire-summary' }, f.summary),
        showBencode ? h('code', { class: 'wire-bencode' }, f.bencode) : null,
      )
    }))
  }

  const poll = () => {
    if (!panel.dialog.isConnected || paused || document.hidden || !getSettings().wire) return
    inflight?.abort()
    const ctrl = new AbortController()
    inflight = ctrl
    void getWire(method, 60, ctrl.signal).then(res => {
      if (inflight !== ctrl) return
      inflight = null
      statusEl.textContent = `${res.frames.length} anonymised frames${method ? ` · filter: ${method}` : ''} (zero IPs)`
      renderFrames(res.frames)
    }).catch(e => {
      if ((e as { name?: string }).name === 'AbortError') return
      if (inflight === ctrl) inflight = null
      statusEl.textContent = 'KRPC wire telemetry unavailable right now.'
    })
  }

  function renderShell() {
    stop()
    if (!getSettings().wire) {
      const enableBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Enable KRPC wire in Settings')
      enableBtn.addEventListener('click', () => updateSettings({ wire: true }))
      panel.body.replaceChildren(
        h('p', {}, 'The KRPC wire teletype is currently paused by your Observatory Settings (Settings → Observatory).'),
        enableBtn,
      )
      return
    }

    const filterBtns = METHODS.map(m => {
      const btn = h('button', { type: 'button', class: 'seg-btn', 'aria-pressed': String(m === method) }, m || 'All')
      btn.addEventListener('click', () => {
        method = m
        renderShell()
      })
      return btn
    })

    const pauseBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-pressed': String(paused) }, paused ? 'Resume' : 'Pause')
    pauseBtn.addEventListener('click', () => {
      paused = !paused
      pauseBtn.setAttribute('aria-pressed', String(paused))
      pauseBtn.textContent = paused ? 'Resume' : 'Pause'
      if (!paused) poll()
    })

    const benBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-pressed': String(showBencode) }, 'Bencode')
    benBtn.addEventListener('click', () => {
      showBencode = !showBencode
      benBtn.setAttribute('aria-pressed', String(showBencode))
      poll()
    })

    const copyCurl = h('button', { type: 'button', class: 'btn-inline' }, 'Copy curl -N')
    copyCurl.addEventListener('click', () => {
      void navigator.clipboard?.writeText(`curl -N "${origin}/wire"`).then(() => {
        copyCurl.textContent = 'Copied'
        setTimeout(() => { if (copyCurl.isConnected) copyCurl.textContent = 'Copy curl -N' }, 1400)
      }).catch(() => { /* ignore */ })
    })

    panel.body.replaceChildren(
      h('p', { class: 'label' }, 'Real-time sample of crawl traffic with all addresses stripped and 160-bit node IDs summarised by prefix & slice.'),
      h('div', { class: 'wire-controls' },
        h('div', { class: 'seg-grid', role: 'group', 'aria-label': 'Filter KRPC method' }, ...filterBtns),
        h('div', { class: 'wire-actions' }, pauseBtn, benBtn, copyCurl),
      ),
      statusEl,
      listEl,
    )

    poll()
    timer = setInterval(poll, 1500)
  }

  renderShell()
}
