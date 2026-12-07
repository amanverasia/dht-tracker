import { BACKOFF_MAX, BACKOFF_MIN, CONNECT_TIMEOUT_MS, HIDDEN_CLOSE_MS, OFFLINE_AFTER, POLL_MS, RETRY_SOCKET_MS, STALE_MS, WATCH_MS, jitter } from './config'
import { reportClientError } from './errors'
import type { Store } from './store'
import type { Frame, Graph, GraphNode, PackedGraph } from './types'

// decodeGraph unpacks the wire graph (see internal/wire Graph.MarshalJSON).
// Nodes or edges pointing outside the frame's tables are dropped.
function decodeGraph(p: PackedGraph | undefined): Graph {
  const orgs = p?.orgs ?? [], clients = p?.clients ?? []
  const inTable = (i: unknown, tab: string[]): i is number => Number.isInteger(i) && (i as number) >= 0 && (i as number) < tab.length
  const all: (GraphNode | undefined)[] = (p?.nodes ?? []).map(([id, angle, country, o, c], idx) =>
    typeof id === 'string' && inTable(o, orgs) && inTable(c, clients)
      ? {
          id, angle: Number(angle) || 0, country: String(country ?? ''),
          asOrg: orgs[o] ?? '', client: clients[c] ?? '',
          ...(p?.hosting?.[idx] ? { hosting: true } : {}),
        }
      : undefined)
  const end = (x: number | string) => (typeof x === 'number' ? all[x]?.id : typeof x === 'string' ? x : undefined)
  const edges: [string, string][] = []
  for (const [a, b] of p?.edges ?? []) {
    const ea = end(a), eb = end(b)
    if (ea !== undefined && eb !== undefined) edges.push([ea, eb])
  }
  const g: Graph = { nodes: all.filter((n): n is GraphNode => n !== undefined), edges }
  if (p?.expired) g.expired = p.expired
  return g
}

// decodeFrame turns a parsed server frame into the store's Frame shape.
// raw is untrusted JSON, narrowed field by field below.
// biome-ignore lint/suspicious/noExplicitAny: see above
export function decodeFrame(raw: any): Frame {
  return { ...raw, graph: decodeGraph(raw?.graph) } as Frame
}

const isObj = (x: unknown): x is Record<string, unknown> => typeof x === 'object' && x !== null && !Array.isArray(x)

// validFrame is the minimum a frame needs before the store may apply it: the
// type, and the objects every update reads. A frame without them is dropped
// whole, so the store is never left half-updated.
export function validFrame(f: unknown): f is Frame {
  if (!isObj(f)) return false
  return (f.type === 'state' || f.type === 'delta') && isObj(f.kpi) && isObj(f.spark) && isObj(f.ring) && isObj(f.graph)
}

interface Opts {
  wsUrl: string; pollUrl: string; WS?: typeof WebSocket; fetchFn?: typeof fetch
  // random feeds the reconnect jitter; tests pass a fixed value.
  random?: () => number
}

export interface Connection { stop(): void; retry(): void }

// connect keeps the store fed: WebSocket first, reconnecting with jittered
// backoff (1 s → 30 s, ±30%) after a drop. If the socket is refused, or
// still CONNECTING after 8 s, before it ever opens (e.g. 503 at the viewer
// cap), poll the cached /api/live every 2 s and retry the socket every
// minute. If a reconnect after a drop fails, poll meanwhile and keep
// retrying with backoff. Polling stops as soon as a socket opens.
// A watchdog drops an open socket that has gone silent for 10 s (checked
// every 5 s and whenever the tab becomes visible) and reconnects at once.
// A tab hidden for a minute closes its socket and stops polling, and
// reconnects the moment it is visible again. Three failures in a row put the
// store offline; retry() tries again at once.
export function connect(store: Store, opts: Opts): Connection {
  const WS = opts.WS ?? WebSocket
  const fetchFn = opts.fetchFn ?? fetch.bind(globalThis)
  const random = opts.random ?? Math.random
  const hasDoc = typeof document !== 'undefined'
  const hidden = () => hasDoc && document.hidden
  let ws: WebSocket | null = null
  let stopped = false
  let suspended = false
  let backoff = BACKOFF_MIN
  let everOpened = false
  // fails counts consecutive failed polls and socket attempts; pollOk says
  // whether the server answered the last poll (so a refused socket is "busy").
  let fails = 0
  let pollOk = false
  const timers = new Set<ReturnType<typeof setTimeout>>()
  let polling: ReturnType<typeof setInterval> | null = null
  let hiddenTimer: ReturnType<typeof setTimeout> | null = null
  // live is the socket that opened and is currently trusted; lastFrame is when
  // it last delivered anything.
  let live: WebSocket | null = null
  let lastFrame = 0

  const later = (fn: () => void, ms: number) => {
    const t = setTimeout(() => { timers.delete(t); fn() }, ms)
    timers.add(t)
    return t
  }
  const cancel = (t: ReturnType<typeof setTimeout>) => { clearTimeout(t); timers.delete(t) }

  const stopPolling = () => { if (polling) { clearInterval(polling); polling = null } }

  const pollStatus = () => (fails >= OFFLINE_AFTER ? 'offline' : pollOk ? 'busy' : 'polling')

  const accept = (raw: unknown): boolean => {
    const f = decodeFrame(raw)
    if (!validFrame(f)) { reportClientError('ws', 'malformed frame dropped'); return false }
    store.apply(f, Date.now())
    return true
  }

  const poll = async () => {
    if (hidden()) return
    let ok = false
    let body: unknown
    try {
      const r = await fetchFn(opts.pollUrl)
      if (r.ok) { body = await r.json(); ok = true }
    } catch { /* counted below */ }
    if (stopped || !polling) return
    if (ok && accept(body)) { fails = 0; pollOk = true } else { fails++; pollOk = false }
    store.setStatus(pollStatus())
  }

  const startPolling = () => {
    if (stopped) return
    store.setStatus(pollStatus())
    if (polling) return
    polling = setInterval(poll, POLL_MS)
    void poll()
  }

  const nextBackoff = () => {
    const wait = backoff
    backoff = Math.min(backoff * 2, BACKOFF_MAX)
    return jitter(wait, random)
  }

  // abandon detaches a socket's handlers and closes it, so its late events
  // are ignored.
  const abandon = (sock: WebSocket) => {
    sock.onopen = sock.onmessage = sock.onclose = sock.onerror = null
    try { sock.close() } catch { /* already gone */ }
    if (ws === sock) ws = null
    if (live === sock) live = null
  }

  function open() {
    if (stopped || suspended) return
    let opened = false
    let done = false
    const sock = new WS(opts.wsUrl)
    ws = sock
    // A socket stuck CONNECTING (a black-holed network) never closes by itself.
    const stuck = later(() => { if (!opened && !done) { abandon(sock); closed() } }, CONNECT_TIMEOUT_MS)
    sock.onopen = () => {
      opened = true
      cancel(stuck)
      live = sock
      lastFrame = Date.now()
      everOpened = true
      backoff = BACKOFF_MIN
      fails = 0
      pollOk = false
      stopPolling()
      store.setStatus('live')
    }
    sock.onmessage = (e: MessageEvent) => {
      lastFrame = Date.now()
      try { accept(JSON.parse(e.data as string)) } catch { /* ignore bad frame */ }
    }
    sock.onerror = () => { /* onclose follows */ }
    sock.onclose = () => closed()
    function closed() {
      if (done) return
      done = true
      cancel(stuck)
      if (ws === sock) ws = null
      if (live === sock) live = null
      if (stopped || suspended) return
      if (opened) {
        // An established socket dropped: reconnect with backoff.
        store.setStatus('reconnecting')
        later(open, nextBackoff())
        return
      }
      fails++
      if (!everOpened) {
        // Refused from the start (viewer cap, blocked): poll, retry the socket each minute.
        reportClientError('ws', 'live socket refused before opening; polling instead')
        startPolling()
        later(open, jitter(RETRY_SOCKET_MS, random))
      } else {
        // A reconnect failed: keep the page fed by polling while backing off.
        startPolling()
        later(open, nextBackoff())
      }
    }
  }

  // reconnectNow abandons the current socket and opens a fresh one straight
  // away, with the backoff reset.
  const reconnectNow = () => {
    for (const t of timers) clearTimeout(t)
    timers.clear()
    if (ws) abandon(ws)
    live = null
    backoff = BACKOFF_MIN
    open()
  }

  // checkStale abandons a silent socket and reconnects.
  const checkStale = () => {
    // A hidden tab's timers are throttled and its frames may pause: judge it on return.
    if (stopped || suspended || hidden() || !live || Date.now() - lastFrame < STALE_MS) return
    store.setStatus('reconnecting')
    reconnectNow()
  }
  const watchdog = setInterval(checkStale, WATCH_MS)

  // suspend closes everything after the tab has been hidden a while.
  const suspend = () => {
    hiddenTimer = null
    if (stopped) return
    suspended = true
    stopPolling()
    for (const t of timers) clearTimeout(t)
    timers.clear()
    if (ws) abandon(ws)
    live = null
  }
  const onVisibility = () => {
    if (hidden()) {
      if (!hiddenTimer && !suspended) hiddenTimer = setTimeout(suspend, HIDDEN_CLOSE_MS)
      return
    }
    if (hiddenTimer) { clearTimeout(hiddenTimer); hiddenTimer = null }
    if (suspended) {
      suspended = false
      fails = 0
      pollOk = false
      store.setStatus('reconnecting')
      reconnectNow()
    } else checkStale()
  }
  if (hasDoc) document.addEventListener('visibilitychange', onVisibility)

  open()
  return {
    stop() {
      stopped = true
      clearInterval(watchdog)
      if (hiddenTimer) clearTimeout(hiddenTimer)
      if (hasDoc) document.removeEventListener('visibilitychange', onVisibility)
      stopPolling()
      for (const t of timers) clearTimeout(t)
      timers.clear()
      ws?.close()
      ws = null
    },
    // retry is the "Retry now" button: forget the failures and reconnect.
    retry() {
      if (stopped) return
      suspended = false
      fails = 0
      pollOk = false
      store.setStatus('reconnecting')
      reconnectNow()
    },
  }
}
