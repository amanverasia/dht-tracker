import { h } from '../dom'
import { bytes, count } from '../format'
import type { Store } from '../store'

export interface TourStep {
  title: string
  hash: string
  body: string
}

export interface Tour {
  id: 'intro' | 'protocol' | 'geography'
  label: string
  steps: TourStep[]
}

export const TOURS: readonly Tour[] = [
  {
    id: 'intro',
    label: '60s Observatory',
    steps: [
      { title: '1. The Live Keyspace Ring', hash: '#ring', body: 'Every DHT node and torrent occupies a 160-bit ID around this 360-slice clock. Blue chords are live lookups; rust ticks mark newly discovered torrents.' },
      { title: '2. Global Network Reach', hash: '#stats/network', body: 'Live world map with real-time solar terminator, plus top countries, autonomous systems, clients, and the 48-hour timelapse scrubber.' },
      { title: '3. Protocol & Compliance', hash: '#stats/protocol', body: 'Measure BEP 42 ID security and BEP 51 indexing compliance by client and country, keyspace anomaly radar, and cross-border referral flows.' },
      { title: '4. Torrents Flowing Through', hash: '#stats/torrents', body: 'See what media types, file extensions, Unicode scripts, and swarm sizes move across the public DHT in the rolling 48-hour window.' },
      { title: '5. Observatory Terminal & curl', hash: '#terminal', body: 'Every live readout is also scriptable from any shell: try curl https://dht-tracker.esdy.cc/map or inspect packets in this browser CLI.' },
    ],
  },
  {
    id: 'protocol',
    label: 'DHT Protocol',
    steps: [
      { title: '1. Keyspace Geometry', hash: '#ring', body: 'Paste any infohash, magnet link, or arbitrary phrase in Ring tools (# hash) to pin its exact SHA-1 coordinate on the ring.' },
      { title: '2. Client & BEP Matrix', hash: '#stats/protocol', body: 'Compare libtorrent, qBittorrent, uTorrent, and exotic DHT implementations by BEP 42/51 adoption and hosting vs residential churn.' },
      { title: '3. Anonymised KRPC Wire', hash: '#wire', body: 'Watch real anonymised KRPC queries and bencode payloads scroll live — stripped of every IP address and port.' },
      { title: '4. Interactive Kademlia Stepper', hash: '#learn/simulator', body: 'Step through an iterative XOR-distance lookup on a toy 8-bit ring to see how queries converge across hops.' },
    ],
  },
  {
    id: 'geography',
    label: 'Sun & Networks',
    steps: [
      { title: '1. Day/Night Solar Map', hash: '#stats/network', body: 'Watch nodes cluster along local evening hours as the solar twilight shadow sweeps across continents.' },
      { title: '2. Follow the Sun Heatmap', hash: '#stats/trends', body: 'Inspect hourly country rhythms alongside macro daily archive rollups kept beyond the 48-hour torrent window.' },
      { title: '3. Head-to-Head Compare', hash: '#compare=DE,JP', body: 'Compare Germany vs Japan (or any two countries or ASNs) side-by-side with dual 24h UTC circadian curves.' },
      { title: '4. Live Referral Graph', hash: '#graph', body: 'Explore the WebGL force graph of active nodes and “this node referred that node” edges over the last 10 minutes.' },
    ],
  },
]

let activeDock: { close(): void } | null = null

export function show(initialId: string | undefined, hooks: { onClose: () => void; store?: Store }) {
  activeDock?.close()

  let tour = TOURS.find(t => t.id === initialId) ?? TOURS[0]
  if (!tour) return
  let idx = 0
  let autoTimer: ReturnType<typeof setInterval> | undefined

  const dock = h('aside', { class: 'tour-dock panel', role: 'region', 'aria-label': 'Guided tour walkthrough' })
  const stepMeta = h('span', { class: 'num tour-step-num' })
  const titleEl = h('h3', { class: 'tour-title' })
  const bodyEl = h('p', { class: 'tour-body' })
  const kpiEl = h('p', { class: 'label tour-kpi' })
  const prevBtn = h('button', { type: 'button', class: 'btn-inline' }, '← Prev')
  const nextBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Next →')
  const autoBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-pressed': 'false' }, '▶ Auto (12s)')
  const closeBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-label': 'Close guided tour' }, '✕')

  const syncLiveKpi = () => {
    const kpi = hooks.store?.state.kpi
    if (!kpi || !hooks.store?.state.ready) {
      kpiEl.textContent = 'Live observatory instrument ready'
      return
    }
    kpiEl.textContent = `Live telemetry: ${count(kpi.nodesAlive)} alive · ${count(kpi.queriesPerSec)} q/s · ${count(kpi.torrentsInWindow)} torrents (${bytes(kpi.bytesIndexed)})`
  }

  const unsubStore = hooks.store?.subscribe(syncLiveKpi)

  const navigateStep = () => {
    const step = tour?.steps[idx]
    if (!step) return
    if (location.hash !== step.hash) location.hash = step.hash
    render()
  }

  const stopAuto = () => {
    clearInterval(autoTimer)
    autoTimer = undefined
    autoBtn.setAttribute('aria-pressed', 'false')
    autoBtn.textContent = '▶ Auto (12s)'
  }

  const close = () => {
    if (!dock.isConnected) return
    stopAuto()
    unsubStore?.()
    window.removeEventListener('keydown', onKey)
    dock.remove()
    if (activeDock?.close === close) activeDock = null
    hooks.onClose()
  }

  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Escape' && !document.querySelector('dialog[open]')) {
      e.preventDefault()
      close()
    }
  }
  window.addEventListener('keydown', onKey)

  prevBtn.addEventListener('click', () => {
    if (!tour) return
    idx = (idx - 1 + tour.steps.length) % tour.steps.length
    navigateStep()
  })

  nextBtn.addEventListener('click', () => {
    if (!tour) return
    idx = (idx + 1) % tour.steps.length
    navigateStep()
  })

  autoBtn.addEventListener('click', () => {
    if (autoTimer) { stopAuto(); return }
    autoBtn.setAttribute('aria-pressed', 'true')
    autoBtn.textContent = '❚❚ Auto (12s)'
    autoTimer = setInterval(() => {
      if (!tour || document.hidden) return
      idx = (idx + 1) % tour.steps.length
      navigateStep()
    }, 12_000)
  })

  closeBtn.addEventListener('click', close)

  function render() {
    if (!tour) return
    const step = tour.steps[idx]
    if (!step) return
    stepMeta.textContent = `Step ${idx + 1} / ${tour.steps.length}`
    titleEl.textContent = step.title
    bodyEl.textContent = step.body
    syncLiveKpi()

    const switchRow = h('div', { class: 'tour-chips', role: 'group', 'aria-label': 'Select tour' },
      ...TOURS.map(t => {
        const b = h('button', { type: 'button', class: 'seg-btn', 'aria-pressed': String(t.id === tour?.id) }, t.label)
        b.addEventListener('click', () => {
          tour = t
          idx = 0
          navigateStep()
        })
        return b
      }),
    )

    dock.replaceChildren(
      h('div', { class: 'tour-head' },
        h('span', { class: 'tour-badge' }, 'GUIDED TOUR'),
        stepMeta,
        h('div', { class: 'tour-head-actions' }, autoBtn, closeBtn),
      ),
      switchRow,
      titleEl,
      bodyEl,
      kpiEl,
      h('div', { class: 'tour-nav' }, prevBtn, nextBtn),
    )
  }

  activeDock = { close }
  document.body.append(dock)
  navigateStep()
}
