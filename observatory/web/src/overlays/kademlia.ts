import { h } from '../dom'

const NS = 'http://www.w3.org/2000/svg'
const s = (tag: string, attrs: Record<string, string | number> = {}, ...children: (Node | string)[]) => {
  const el = document.createElementNS(NS, tag)
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v))
  el.append(...children)
  return el
}

// 16 fixed nodes spanning an 8-bit toy DHT ring (0x00..0xff), running purely
// locally in the browser with zero network requests.
const TOY_NODES = [0x05, 0x14, 0x29, 0x3a, 0x4c, 0x5e, 0x68, 0x75, 0x87, 0x97, 0xa8, 0xb9, 0xc4, 0xd5, 0xe8, 0xf6] as const
const PRESETS = [0xe8, 0x97, 0x3a, 0xc4] as const
const DEFAULT_TARGET = PRESETS[0]

function hex2(n: number): string {
  return '0x' + n.toString(16).padStart(2, '0')
}

function bin8(n: number): string {
  return n.toString(2).padStart(8, '0')
}

// Build realistic Kademlia routing contacts per node: one contact per shared
// prefix bucket + closest neighbours, guaranteeing convergence to any ID.
function contactsFor(id: number): number[] {
  const out: number[] = []
  for (let bit = 7; bit >= 0; bit--) {
    const mask = 1 << bit
    const candidates = TOY_NODES.filter(n => n !== id && ((n ^ id) & mask) !== 0 && ((n ^ id) < (mask << 1)))
    const picked = candidates[id % candidates.length]
    if (picked !== undefined) out.push(picked)
  }
  const near = [...TOY_NODES].filter(n => n !== id).sort((a, b) => (a ^ id) - (b ^ id)).slice(0, 3)
  return [...new Set([...out, ...near])]
}

interface Hop {
  from: number
  queried: number
  returned: number[]
  dist: number
}

interface SimState {
  target: number
  shortlist: number[]
  queried: Set<number>
  hops: Hop[]
  done: boolean
}

function initSim(target: number): SimState {
  const start = TOY_NODES[0]
  return {
    target,
    shortlist: [start, ...contactsFor(start)].filter((v, i, a) => a.indexOf(v) === i).sort((a, b) => (a ^ target) - (b ^ target)),
    queried: new Set([start]),
    hops: [],
    done: start === target,
  }
}

function stepSim(st: SimState): boolean {
  if (st.done) return false
  const next = st.shortlist.find(n => !st.queried.has(n))
  if (next === undefined) {
    st.done = true
    return false
  }
  st.queried.add(next)
  const replies = [...contactsFor(next), next]
    .sort((a, b) => (a ^ st.target) - (b ^ st.target))
    .slice(0, 3)
  const merged = new Set([...st.shortlist, ...replies])
  st.shortlist = [...merged].sort((a, b) => (a ^ st.target) - (b ^ st.target))
  const lastHop = st.hops[st.hops.length - 1]
  const prev = lastHop ? lastHop.queried : TOY_NODES[0]
  st.hops.push({ from: prev, queried: next, returned: replies, dist: next ^ st.target })
  if (next === st.target || st.shortlist.slice(0, 2).every(n => st.queried.has(n))) {
    st.done = true
  }
  return true
}

function pointOnRing(id: number, r = 92): [number, number] {
  const angle = (id / 256) * Math.PI * 2 - Math.PI / 2
  return [Math.cos(angle) * r, Math.sin(angle) * r]
}

export function mountKademliaStepper(): HTMLElement {
  const root = h('div', { class: 'kademlia-sim' })
  let state = initSim(DEFAULT_TARGET)
  let timer: number | undefined

  const targetSel = h('select', { 'aria-label': 'Target infohash' },
    ...PRESETS.map(p => h('option', { value: String(p) }, `Target ${hex2(p)} (${bin8(p)})`)),
  ) as HTMLSelectElement
  const stepBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Step')
  const playBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Play')
  const resetBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Reset')
  const statusEl = h('p', { class: 'label sim-status' })
  const logEl = h('ol', { class: 'sim-log' })
  const svg = s('svg', { viewBox: '-125 -125 250 250', class: 'sim-ring', role: 'img', 'aria-label': '8-bit Kademlia lookup ring' })

  const stopPlay = () => {
    if (timer !== undefined) {
      window.clearInterval(timer)
      timer = undefined
      playBtn.textContent = 'Play'
    }
  }

  const draw = () => {
    const children: SVGElement[] = [
      s('circle', { cx: 0, cy: 0, r: 92, class: 'sim-track' }),
      s('circle', { cx: 0, cy: 0, r: 56, class: 'sim-inner-track' }),
    ]
    for (const hop of state.hops) {
      const [x1, y1] = pointOnRing(hop.from)
      const [x2, y2] = pointOnRing(hop.queried)
      children.push(s('line', { x1: x1.toFixed(1), y1: y1.toFixed(1), x2: x2.toFixed(1), y2: y2.toFixed(1), class: 'sim-hop' }))
    }
    const [tx, ty] = pointOnRing(state.target, 108)
    children.push(s('text', { x: tx.toFixed(1), y: (ty + 3).toFixed(1), class: 'sim-target-label' }, `★ ${hex2(state.target)}`))

    for (const id of TOY_NODES) {
      const [x, y] = pointOnRing(id)
      const isStart = id === TOY_NODES[0]
      const isTarget = id === state.target
      const queried = state.queried.has(id)
      const cls = isTarget && queried ? 'sim-node hit' : isStart ? 'sim-node start' : queried ? 'sim-node visited' : 'sim-node'
      children.push(s('circle', { cx: x.toFixed(1), cy: y.toFixed(1), r: queried || isTarget ? 5 : 3.5, class: cls }))
      const [lx, ly] = pointOnRing(id, 74)
      children.push(s('text', { x: lx.toFixed(1), y: (ly + 3).toFixed(1), class: 'sim-node-label' }, hex2(id)))
    }
    svg.replaceChildren(...children)

    const best = state.shortlist[0] ?? TOY_NODES[0]
    const dist = best ^ state.target
    statusEl.textContent = state.done
      ? `Converged in ${state.hops.length} hops · closest ${hex2(best)} (XOR distance ${hex2(dist)} = ${bin8(dist)})`
      : `Step ${state.hops.length}: shortlist head ${hex2(best)} (XOR distance ${hex2(dist)}) · next candidate ready`
    stepBtn.disabled = state.done

    logEl.replaceChildren(
      h('li', {}, `Start at ${hex2(TOY_NODES[0])} looking for ${hex2(state.target)} (${bin8(state.target)})`),
      ...state.hops.map((hp, i) => h('li', {},
        `Hop ${i + 1}: ask ${hex2(hp.queried)} (XOR ${bin8(hp.dist)}) -> knows ${hp.returned.map(hex2).join(', ')}`,
      )),
    )
  }

  stepBtn.addEventListener('click', () => {
    stopPlay()
    stepSim(state)
    draw()
  })
  resetBtn.addEventListener('click', () => {
    stopPlay()
    state = initSim(Number(targetSel.value) || DEFAULT_TARGET)
    draw()
  })
  targetSel.addEventListener('change', () => {
    stopPlay()
    state = initSim(Number(targetSel.value) || DEFAULT_TARGET)
    draw()
  })
  playBtn.addEventListener('click', () => {
    if (timer !== undefined) { stopPlay(); return }
    if (state.done) state = initSim(Number(targetSel.value) || DEFAULT_TARGET)
    playBtn.textContent = 'Pause'
    timer = window.setInterval(() => {
      if (!root.isConnected || !stepSim(state)) {
        stopPlay()
      }
      if (root.isConnected) draw()
    }, 900)
  })

  root.append(
    h('div', { class: 'sim-controls' }, targetSel, stepBtn, playBtn, resetBtn),
    statusEl,
    h('div', { class: 'sim-stage' }, svg, logEl),
  )
  draw()
  return root
}
