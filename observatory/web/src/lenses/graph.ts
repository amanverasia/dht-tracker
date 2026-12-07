import { Graph } from '@cosmos.gl/graph'
import { reportClientError } from '../errors'
import { h, placeTip } from '../dom'
import { helpLink } from '../help'
import { overlayHash } from './route'
import type { Store } from '../store'
import { cssVar } from '../theme'
import { SPACE_SIZE, buildArrays, palette } from './graph-model'
import type { Lens } from './types'

interface Opts { onRing: () => void; onKiosk?: () => void; hasWebGL?: () => boolean }

// webgl probes for WebGL2 and releases the probe context straight away, so it
// does not count against the browser's context limit.
function webgl(): boolean {
  try {
    const gl = document.createElement('canvas').getContext('webgl2')
    if (!gl) return false
    gl.getExtension('WEBGL_lose_context')?.loseContext()
    return true
  } catch { return false }
}

function fallback(root: HTMLElement, onRing: () => void): HTMLElement {
  const fb = h('div', { class: 'lens-fallback' },
    h('p', {}, 'The graph lens needs WebGL, which this browser does not offer.'),
    h('button', { onclick: () => onRing() }, 'Back to the ring'))
  root.append(fb)
  return fb
}

// pointerOf digs the mouse event out of whatever cosmos.gl hands the hover
// callback (a MouseEvent, or a d3 zoom/drag event wrapping one).
function pointerOf(ev: unknown): MouseEvent | undefined {
  if (ev instanceof MouseEvent) return ev
  const src = (ev as { sourceEvent?: unknown } | undefined)?.sourceEvent
  return src instanceof MouseEvent ? src : undefined
}

export function mountGraph(root: HTMLElement, store: Store, opts: Opts): Lens {
  if (!(opts.hasWebGL ?? webgl)()) {
    const fb = fallback(root, opts.onRing)
    return { destroy: () => fb.remove() }
  }

  const div = h('div', { class: 'graph', role: 'img', 'aria-label': 'Referral graph: which DHT node told the crawler about which, over the last 10 minutes' })
  const tip = h('div', { class: 'graph-tip', hidden: true })
  // The legend's header and colour toggle are built once, so a focused
  // toggle survives the 2 s rebuilds; only texts and the rows change.
  const legendLabel = h('span', { class: 'label' })
  const modeBtn = h('button', { 'aria-pressed': 'false' })
  const freezeBtn = h('button', { type: 'button', 'aria-pressed': 'false' }, '❚❚ freeze')
  const kioskBtn = opts.onKiosk ? h('button', { type: 'button' }, '⛶ kiosk') : null
  // Announced politely, and only when the colour mode or the connection
  // changes (the legend's counts move every 2 s and would chatter).
  const summary = h('div', { class: 'sr-only', role: 'status', 'aria-live': 'polite' })
  const legendRows = h('div', { class: 'legend-rows' })
  // A keyboard path to the network-owner panel (the graph itself is a canvas):
  // the networks with the most nodes on screen. Must remain the first <select>
  // inside .graph-legend.
  const orgSel = h('select', { 'aria-label': 'Explore a network: open the panel of one of the networks in the graph' })
  orgSel.addEventListener('change', () => {
    const org = orgSel.value
    orgSel.value = ''
    if (org) location.hash = overlayHash({ kind: 'as', id: org })
  })
  const filterSel = h('select', { class: 'graph-filter', 'aria-label': 'Filter visible nodes by client or country' })
  filterSel.addEventListener('change', () => { activeFilter = filterSel.value; rebuild() })
  const isoInfo = h('span', { class: 'label' })
  const isoInspect = h('a', { class: 'entity-link', hidden: true })
  const isoClear = h('button', { type: 'button' }, 'clear 1-hop')
  const isolateBar = h('div', { class: 'graph-isolate', hidden: true }, isoInfo, isoInspect, isoClear)
  isoClear.addEventListener('click', () => { isolatedId = undefined; rebuild() })

  const explore = h('label', { class: 'label explore' }, 'explore a network ', orgSel, ' ', helpLink('networks', 'network owners'))
  const filterWrap = h('label', { class: 'label explore' }, 'focus ', filterSel)
  const controls = h('div', { class: 'graph-controls' }, explore, filterWrap)
  const legend = h('div', { class: 'panel graph-legend' },
    h('div', { class: 'panel-head' }, legendLabel, modeBtn, freezeBtn, kioskBtn),
    legendRows, controls, isolateBar)
  root.append(div, tip, legend, summary)
  const MODES = ['client', 'country', 'hosting'] as const
  let mode: typeof MODES[number] = 'client'
  let frozen = false
  let activeFilter = ''
  let isolatedId: string | undefined
  modeBtn.addEventListener('click', () => {
    mode = MODES[(MODES.indexOf(mode) + 1) % MODES.length] ?? 'client'
    rebuild()
  })
  if (kioskBtn && opts.onKiosk) kioskBtn.addEventListener('click', () => opts.onKiosk?.())
  let ids: string[] = []
  let first = true
  // Follows the setting live.
  const motion = matchMedia('(prefers-reduced-motion: reduce)')
  let reduced = motion.matches

  const themed = () => ({
    backgroundColor: cssVar('--bg') || '#f4f1ea',
    linkDefaultColor: cssVar('--hair') || '#d8d2c4',
  })

  const fail = (why: string): Lens => {
    reportClientError('lens', why)
    div.remove(); tip.remove(); legend.remove(); summary.remove()
    const fb = fallback(root, opts.onRing)
    return { destroy: () => fb.remove() }
  }

  // The constructor can throw (no GPU, a lost context): leave nothing of
  // this lens in the page when it does.
  let graph: Graph
  try {
    graph = new Graph(div, {
    ...themed(),
    spaceSize: SPACE_SIZE,
    pointDefaultSize: 3,
    linkDefaultWidth: 0.5,
    linkDefaultArrows: false,
    simulationGravity: 0.2,
    simulationRepulsion: 1.0,
    simulationLinkSpring: 1.0,
    simulationLinkDistance: 6,
    fitViewOnInit: true,
    enableDrag: true,
    pixelRatio: Math.min(window.devicePixelRatio || 1, 2),
    onPointMouseOver: (index, _pos, event) => {
      const id = ids[index]
      const nd = id === undefined ? undefined : store.state.nodes.get(id)
      if (!nd) return
      // Untrusted strings (AS org, client): textContent only.
      tip.textContent = `${nd.id.slice(0, 8)} · ${nd.country || '??'} · ${nd.asOrg || 'unknown network'} · ${nd.client || 'unknown client'} · click to isolate 1-hop`
      const me = pointerOf(event)
      tip.hidden = false
      if (me) placeTip(tip, me.clientX, me.clientY)
    },
    onPointMouseOut: () => { tip.hidden = true },
    onPointClick: index => {
      const id = ids[index]
      if (id === undefined) return
      isolatedId = isolatedId === id ? undefined : id
      rebuild()
    },
    })
  } catch (e) {
    return fail(`graph construction failed: ${e instanceof Error ? e.message : String(e)}`)
  }

  const cat = () => ['--cat1', '--cat2', '--cat3', '--cat4', '--cat5', '--cat6'].map(v => cssVar(v) || '#888888')

  // heat runs the layout from the given energy. With reduced motion the
  // first layout is settled offscreen, in synchronous steps on a paused
  // simulation, so the graph appears laid out instead of animating there.
  // Later updates never take that path (it would block the main thread every
  // few seconds and leave the simulation paused): with reduced motion they
  // keep the carried-over positions, otherwise they reheat gently.
  const heat = (alpha: number, settle: boolean) => {
    if (frozen || (reduced && !settle)) return
    graph.start(alpha)
    if (!reduced) return
    graph.pause()
    for (let i = 0; i < Math.round(300 * alpha); i++) graph.step()
  }

  freezeBtn.addEventListener('click', () => {
    frozen = !frozen
    freezeBtn.setAttribute('aria-pressed', String(frozen))
    freezeBtn.textContent = frozen ? '▶ live' : '❚❚ freeze'
    if (frozen) graph.pause()
    else if (!reduced && !document.hidden) { try { graph.unpause(); graph.start(0.3) } catch { /* not ready */ } }
  })

  // built is what the buffers on the GPU were made from. Rebuilding copies
  // every node and edge and uploads them, so it happens only when the graph,
  // the colour mode, filter, 1-hop selection or connection state changed, or on a theme switch.
  let built = ''
  let orgKey = ''
  let filterKey = ''
  let saidKey = ''
  let themeGen = 0
  function rebuild() {
    if (document.hidden) return
    const key = `${store.graphVersion}|${mode}|${activeFilter}|${isolatedId ?? ''}|${store.status}|${themeGen}`
    if (key === built) return
    built = key
    const nodes = [...store.state.nodes.values()]
    const edges = [...store.state.edges.values()]
    const prev = new Map<string, [number, number]>()
    if (ids.length && graph.isReady) {
      const cur = graph.getPointPositions()
      ids.forEach((id, i) => { prev.set(id, [cur[i * 2] ?? 0, cur[i * 2 + 1] ?? 0]) })
    }
    const isoNeighbors = new Set<string>()
    if (isolatedId) {
      isoNeighbors.add(isolatedId)
      for (const [a, b] of edges) {
        if (a === isolatedId) isoNeighbors.add(b)
        else if (b === isolatedId) isoNeighbors.add(a)
      }
    }
    const matchesFilter = (nd: { client: string; country: string }) => {
      if (!activeFilter) return true
      if (activeFilter.startsWith('c:')) return (nd.client || 'unknown') === activeFilter.slice(2)
      if (activeFilter.startsWith('g:')) return (nd.country || '??') === activeFilter.slice(2)
      return true
    }
    const pal = palette(nodes, mode, cat(), cssVar('--cat-other') || '#8a8477')
    const colorOf = (activeFilter || isolatedId)
      ? (nd: Parameters<typeof pal.colorOf>[0]) => {
          const base = pal.colorOf(nd)
          const visible = matchesFilter(nd) && (!isolatedId || isoNeighbors.has(nd.id))
          return visible ? base : ([base[0], base[1], base[2], 0.1] as [number, number, number, number])
        }
      : pal.colorOf
    const arr = buildArrays(nodes, edges, prev, colorOf)
    const changed = arr.ids.length !== ids.length || arr.ids.some(id => !prev.has(id))
    ids = arr.ids
    graph.setPointPositions(arr.positions, true)
    graph.setLinks(arr.links)
    graph.setPointColors(arr.colors)
    graph.render(undefined, 0) // snap: positions are carried over, nothing to animate
    // cosmos.gl v3's render() no longer (re)starts the simulation; reheat it
    // fully on the first layout and gently when the node set changed.
    if (first) { if (ids.length) { heat(1, true); first = false } } else if (changed) heat(0.3, false)

    const lost = store.status === 'polling' || store.status === 'busy' || store.status === 'offline'
    legendLabel.textContent = lost
      ? `${nodes.length} nodes · ${edges.length} referrals · paused: the graph needs a live connection (${store.status === 'offline' ? 'offline' : 'polling now'})`
      : `${nodes.length} nodes · ${edges.length} referrals · last 10 min`
    modeBtn.textContent = `colour: ${mode}`
    modeBtn.setAttribute('aria-pressed', String(mode !== 'client'))
    const isoNode = isolatedId ? store.state.nodes.get(isolatedId) : undefined
    isolateBar.hidden = !isoNode
    if (isoNode) {
      isoInfo.textContent = `1-hop: ${isoNode.id.slice(0, 8)} (${isoNeighbors.size - 1} peers)`
      if (isoNode.asOrg) {
        isoInspect.href = overlayHash({ kind: 'as', id: isoNode.asOrg })
        isoInspect.textContent = isoNode.asOrg
        isoInspect.hidden = false
      } else {
        isoInspect.hidden = true
      }
    }
    const said = `${mode}|${lost}`
    if (said !== saidKey) {
      saidKey = said
      summary.textContent = `Graph coloured by ${mode}${lost ? ' (paused: no live connection)' : ''}: ${pal.legend.slice(0, 4).map(l => `${l.key} ${l.count}`).join(', ')}`
    }
    // The network picker lists the busiest networks on screen; it is rebuilt
    // only when that list changes, so an open picker survives the 2 s refresh.
    const perOrg = new Map<string, number>()
    const perCli = new Map<string, number>()
    const perCo = new Map<string, number>()
    for (const nd of nodes) {
      if (nd.asOrg) perOrg.set(nd.asOrg, (perOrg.get(nd.asOrg) ?? 0) + 1)
      perCli.set(nd.client || 'unknown', (perCli.get(nd.client || 'unknown') ?? 0) + 1)
      perCo.set(nd.country || '??', (perCo.get(nd.country || '??') ?? 0) + 1)
    }
    const orgs = [...perOrg].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, 12).map(([o]) => o)
    if (orgs.join('\n') !== orgKey) {
      orgKey = orgs.join('\n')
      orgSel.replaceChildren(h('option', { value: '' }, 'choose…'), ...orgs.map(o => h('option', { value: o }, o)))
    }
    const topCli = [...perCli].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, 6).map(([c]) => c)
    const topCo = [...perCo].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, 6).map(([c]) => c)
    const nextFilterKey = `${topCli.join('|')}#${topCo.join('|')}`
    if (nextFilterKey !== filterKey) {
      filterKey = nextFilterKey
      filterSel.replaceChildren(
        h('option', { value: '' }, 'all nodes'),
        ...topCli.map(c => h('option', { value: `c:${c}` }, `client: ${c}`)),
        ...topCo.map(c => h('option', { value: `g:${c}` }, `country: ${c}`)),
      )
      filterSel.value = activeFilter
    }
    legendRows.replaceChildren(...pal.legend.map(l => h('span', { style: 'display:inline-flex;align-items:center;gap:4px;margin-right:10px' },
      h('i', { style: `display:inline-block;width:8px;height:8px;border-radius:50%;background:${l.color}` }), `${l.key} (${l.count})`)))
  }

  let fb: HTMLElement | null = null
  let destroyed = false
  let tornDown = false
  let timer: ReturnType<typeof setInterval> | undefined
  function onTheme() { graph.setConfigPartial(themed()); themeGen++; rebuild() }
  let pausedByHide = false
  function onVis() {
    if (document.hidden) { if (graph.isSimulationRunning) { graph.pause(); pausedByHide = true } return }
    if (pausedByHide) { graph.unpause(); pausedByHide = false }
    rebuild()
  }
  // Leaving reduced motion mid-session lets the layout move again.
  function onMotion(e: { matches: boolean }) {
    reduced = e.matches
    if (!reduced && !document.hidden) { try { graph.unpause(); graph.start(0.3) } catch { /* not ready */ } }
  }
  function teardown() {
    if (tornDown) return
    tornDown = true
    clearInterval(timer)
    window.removeEventListener('themechange', onTheme)
    document.removeEventListener('visibilitychange', onVis)
    motion.removeEventListener('change', onMotion)
    try { graph.destroy() } catch { /* device never came up */ }
    div.remove(); tip.remove(); legend.remove(); summary.remove()
  }
  try {
    rebuild()
    timer = setInterval(rebuild, 2000)
    window.addEventListener('themechange', onTheme)
    document.addEventListener('visibilitychange', onVis)
    motion.addEventListener('change', onMotion)
  } catch (e) {
    teardown()
    return fail(`graph setup failed: ${e instanceof Error ? e.message : String(e)}`)
  }
  // cosmos.gl creates its GPU device asynchronously: the constructor succeeds
  // even when that later fails, so fall back when ready rejects.
  graph.ready.catch(() => {
    reportClientError('lens', 'graph GPU device failed; using the list fallback')
    if (destroyed) return
    teardown()
    fb = fallback(root, opts.onRing)
  })
  return {
    destroy() {
      destroyed = true
      teardown()
      fb?.remove()
    },
  }
}
