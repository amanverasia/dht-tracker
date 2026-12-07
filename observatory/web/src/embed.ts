import './embed.css'
import { bytes, count } from './format'
import { pointAt, sliceAngle, SLICES } from './lenses/ring-math'
import type { Frame } from './types'

// The embeddable card at /embed: live KPIs and a mini ring, for an iframe.
// It polls the cached /api/live?lite=1 (an edge-cached answer every couple of
// seconds) rather than opening a WebSocket, so any number of embeds cost the
// server nothing extra and never take a live-viewer slot. It shows only what
// the main page shows: counts and the 360 slice intensities.

const SITE = 'https://dht-tracker.esdy.cc/'
const POLL_MS = 5000

const el = <K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Record<string, string> = {}, ...kids: (Node | string)[]) => {
  const e = document.createElement(tag)
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v)
  e.append(...kids)
  return e
}

// themeFrom reads ?theme=light|dark; anything else follows the visitor's system theme.
export function themeFrom(search: string): 'light' | 'dark' | undefined {
  const t = new URLSearchParams(search).get('theme')
  return t === 'light' || t === 'dark' ? t : undefined
}

// drawRing paints the mini ring: a circle with a bar per slice, as tall as that slice is busy.
export function drawRing(ctx: CanvasRenderingContext2D, slices: number[], size: number, ink: string, accent: string) {
  const cx = size / 2, cy = size / 2, R = size * 0.34, amp = size * 0.14
  ctx.clearRect(0, 0, size, size)
  ctx.strokeStyle = ink
  ctx.lineWidth = 1
  ctx.beginPath()
  ctx.arc(cx, cy, R, 0, Math.PI * 2)
  ctx.stroke()
  ctx.strokeStyle = accent
  ctx.lineWidth = Math.max(1, ((Math.PI * 2 * R) / SLICES) * 0.8)
  ctx.beginPath()
  for (let i = 0; i < SLICES; i++) {
    const v = (slices[i] ?? 0) / 255
    if (v <= 0.02) continue
    const [x1, y1] = pointAt(cx, cy, R + 1, sliceAngle(i))
    const [x2, y2] = pointAt(cx, cy, R + 1 + v * amp, sliceAngle(i))
    ctx.moveTo(x1, y1)
    ctx.lineTo(x2, y2)
  }
  ctx.stroke()
}

export function mountEmbed(root: HTMLElement, opts: { fetchFn?: typeof fetch; search?: string } = {}) {
  const theme = themeFrom(opts.search ?? location.search)
  if (theme) document.documentElement.dataset.theme = theme
  const doFetch = opts.fetchFn ?? fetch.bind(globalThis)
  const val = (label: string) => {
    const dd = el('dd', {}, '—')
    return { dt: el('dt', {}, label), dd }
  }
  const nodes = val('nodes alive'), torrents = val('torrents · 48h'), bytesV = val('bytes indexed'), qps = val('queries / s')
  const dl = el('dl', { class: 'kpis' }, nodes.dt, nodes.dd, torrents.dt, torrents.dd, bytesV.dt, bytesV.dd, qps.dt, qps.dd)
  const canvas = el('canvas', { class: 'ring', role: 'img', 'aria-label': 'Mini keyspace ring: crawl activity across the DHT ID space' })
  const status = el('span', { class: 'dot', 'data-state': 'connecting', role: 'status' }, 'connecting…')
  const open = el('a', { href: SITE, target: '_blank', rel: 'noopener' }, 'dht-tracker.esdy.cc ↗')
  const card = el('main', { class: 'card', 'aria-label': 'Live DHT statistics' },
    el('h1', {}, el('span', {}, el('span', { class: 'kicker' }, 'Estudely '), 'DHT Tracker'), open),
    dl, canvas, el('div', { class: 'foot' }, status, el('span', {}, 'last 15 min · 48 h window')))
  root.append(card)

  const ctx = canvas.getContext('2d')
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  canvas.width = canvas.height = Math.round(120 * dpr)
  const css = (n: string, d: string) => getComputedStyle(document.documentElement).getPropertyValue(n).trim() || d
  const paint = (f: Frame) => {
    nodes.dd.textContent = count(f.kpi.nodesAlive)
    torrents.dd.textContent = count(f.kpi.torrentsInWindow)
    bytesV.dd.textContent = bytes(f.kpi.bytesIndexed)
    qps.dd.textContent = count(f.kpi.queriesPerSec)
    if (ctx) {
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      drawRing(ctx, f.ring.slices ?? [], 120, css('--ink', '#1c1b19'), css('--blue', '#2b4c7e'))
    }
    canvas.setAttribute('aria-label', `Mini keyspace ring. ${count(f.kpi.nodesAlive)} nodes alive, ${count(f.kpi.torrentsInWindow)} torrents in the last 48 hours.`)
  }
  const setStatus = (state: 'live' | 'offline', text: string) => {
    status.dataset.state = state
    if (status.textContent !== text) status.textContent = text
  }
  let timer: ReturnType<typeof setTimeout> | undefined
  let stopped = false
  const poll = async () => {
    if (stopped) return
    if (!document.hidden) {
      try {
        const r = await doFetch('/api/live?lite=1')
        if (!r.ok) throw new Error(String(r.status))
        const f = (await r.json()) as Frame
        paint(f)
        const at = new Date()
        setStatus('live', `live · ${String(at.getHours()).padStart(2, '0')}:${String(at.getMinutes()).padStart(2, '0')}:${String(at.getSeconds()).padStart(2, '0')}`)
      } catch { setStatus('offline', 'offline, retrying') }
    }
    timer = setTimeout(poll, POLL_MS)
  }
  void poll()
  const onVis = () => { if (!document.hidden) { clearTimeout(timer); void poll() } }
  document.addEventListener('visibilitychange', onVis)
  return {
    destroy() { stopped = true; clearTimeout(timer); document.removeEventListener('visibilitychange', onVis); card.remove() },
  }
}

const app = document.getElementById('app')
if (app) mountEmbed(app)
