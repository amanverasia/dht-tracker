import { getKeyspace } from '../api'
import { h, placeTip } from '../dom'
import { reportClientError } from '../errors'
import { sliceRange } from '../format'
import { getSettings } from '../settings'
import type { Store } from '../store'
import { cssVar } from '../theme'
import type { LookupTrace } from '../types'
import { sliceOf, xorBands } from './keyspace'
import { RING_AMP, SLICES, activityLabel, angleToSlice, ease, heightAt, pointAt, ringBottomReserve, ringGeometry, sliceAngle } from './ring-math'
import { mountRingTools, type Api } from './ring-tools'
import { hopsShown, replayDone } from './replay'
import { download, fileName, render as renderImage } from './image'
import type { Lens } from './types'
import { summarizeWeather, type WeatherSummary } from './weather'

interface Opts {
  raf?: (cb: FrameRequestCallback) => number; caf?: (id: number) => void
  // key is an infohash (40 hex) to highlight from the start; onKey hears each
  // change the reader makes, so the URL can say it.
  key?: string; onKey?: (hex: string | undefined) => void
  onKiosk?: () => void
  api?: Api
}

// A RingView is the ring lens plus the infohash it highlights.
export type RingView = Lens & { key(): string | undefined; apply(key: string | undefined): void }

export function mountRing(root: HTMLElement, store: Store, opts: Opts = {}): RingView {
  const raf = opts.raf ?? requestAnimationFrame.bind(window)
  const caf = opts.caf ?? cancelAnimationFrame.bind(window)
  // The canvas takes focus: arrow keys walk a cursor round the 360 slices
  // and the same text as the hover tooltip goes to a live region.
  const canvas = h('canvas', {
    'aria-label': 'Keyspace ring: live crawl activity across the 160-bit DHT keyspace. Arrow keys move between slices.',
    role: 'application', tabindex: 0,
  })
  const tip = h('div', { class: 'ring-tip', hidden: true })
  const sliceLive = h('div', { class: 'sr-only', role: 'status', 'aria-live': 'polite' })
  const ctx0 = canvas.getContext('2d')
  if (!ctx0) {
    // No 2D canvas (a locked-down browser): say so instead of a blank page.
    const msg = h('p', { class: 'lens-fallback' }, 'The ring needs a 2D canvas, which this browser does not offer. The Stats view still works.')
    root.append(msg)
    return { destroy: () => msg.remove(), key: () => undefined, apply: () => {} }
  }
  root.append(canvas, tip, sliceLive)
  const ctx: CanvasRenderingContext2D = ctx0
  const heights = new Float32Array(SLICES)
  // Follows the setting live, so toggling it needs no reload.
  const motion = matchMedia('(prefers-reduced-motion: reduce)')
  let reduced = motion.matches
  const onMotion = (e: { matches: boolean }) => { reduced = e.matches; still.at = -Infinity }
  motion.addEventListener('change', onMotion)
  let cursor = -1
  const topBar = h('div', { class: 'ring-top-bar' })
  root.append(topBar)
  const tools = mountRingTools(topBar, {
    api: opts.api, reduced: () => reduced, onKey: k => opts.onKey?.(k),
    onKiosk: opts.onKiosk,
    onSave: () => { void saveImage() },
  })
  if (opts.key) tools.setKey(opts.key, { quiet: true })

  // Keyspace weather status pill: polls /api/keyspace when Settings -> Weather is on.
  const weatherBtn = h('button', { type: 'button', class: 'weather-pill', hidden: true, 'aria-live': 'polite' })
  topBar.append(weatherBtn)
  let weatherSummary: WeatherSummary = summarizeWeather(undefined)
  const fetchKs = () => (opts.api?.keyspace ? opts.api.keyspace() : getKeyspace())
  const refreshWeather = () => {
    if (!getSettings().weather) { weatherBtn.hidden = true; return }
    void fetchKs().then(ks => {
      if (!canvas.isConnected || !getSettings().weather) return
      weatherSummary = summarizeWeather(ks)
      weatherBtn.textContent = weatherSummary.pillText
      weatherBtn.title = weatherSummary.headline
      weatherBtn.classList.toggle('alert', !weatherSummary.isUniform)
      weatherBtn.hidden = !weatherSummary.hasData
      topReadAt = -Infinity
    }).catch(() => { /* optional telemetry */ })
  }
  const weatherTimer = setInterval(() => { if (!document.hidden && getSettings().weather) refreshWeather() }, 15_000)
  weatherBtn.addEventListener('click', () => {
    if (weatherSummary.topSlice === undefined) { tools.el.open = true; return }
    cursor = weatherSummary.topSlice
    const text = `${sliceText(cursor)} · ${weatherSummary.headline}`
    sliceLive.textContent = text
    tip.textContent = text
    tip.hidden = false
    const r = canvas.getBoundingClientRect()
    const { cx, cy, R } = geometry()
    const [px, py] = pointAt(cx, cy, R * 1.1, sliceAngle(cursor))
    placeTip(tip, r.left + px, r.top + py)
  })
  const onSettingsChange = () => { readColors(); topReadAt = -Infinity; if (getSettings().weather) refreshWeather(); else weatherBtn.hidden = true }
  window.addEventListener('settingschange', onSettingsChange)
  if (getSettings().weather) refreshWeather()

  let W = 0, H = 0, dpr = 1, slow = 0, id = 0, running = true
  let colors = { ink: '#1c1b19', blue: '#2b4c7e', rust: '#c2410c', muted: '#6b665c' }

  const readColors = () => {
    colors = { ink: cssVar('--ink') || colors.ink, blue: cssVar('--blue') || colors.blue, rust: cssVar('--rust') || colors.rust, muted: cssVar('--muted') || colors.muted }
  }
  const resize = () => {
    const r = root.getBoundingClientRect()
    W = r.width || 800
    H = r.height || 600
    dpr = Math.min(window.devicePixelRatio || 1, slow > 30 ? 1 : 2)
    canvas.width = Math.round(W * dpr)
    canvas.height = Math.round(H * dpr)
  }
  // The top bar's bottom edge (it sits 12 px down and wraps onto several
  // rows on narrow screens); re-read twice a second, as it changes height
  // without the canvas resizing (the first-visit hint going, for one).
  // The Ring tools' closed summary sits under the top bar, so the ring starts below it.
  const TOOLS_H = 40
  let topEdge = 64, bottomEdge = 0, topReadAt = -Infinity
  const geometry = () => {
    const now = performance.now()
    if (now - topReadAt > 500) {
      topReadAt = now
      const h = parseFloat(cssVar('--top-h'))
      topEdge = (Number.isFinite(h) ? h : 52) + 12 + (parseFloat(cssVar('--sat')) || 0) + TOOLS_H
      bottomEdge = parseFloat(cssVar('--sab')) || 0
      // Keep the 0x80 label clear of what really sits under the ring: the
      // footer (two or three lines on desktop, more on phones) and, with no
      // sheet open, the phone sheet bar. Their heights change with the links
      // and the width, so measure them rather than trust the fixed reserve.
      // (An open sheet covers the ring anyway, so it does not move it.)
      const hud = document.querySelector<HTMLElement>('.hud')
      const sheetOpen = !!hud?.dataset.sheet && hud.dataset.sheet !== 'none'
      const base = canvas.getBoundingClientRect().top
      const tr = topBar.getBoundingClientRect()
      if (tr.height > 0) topEdge = Math.max(topEdge, tr.bottom - base + 20)
      let obstacle = H
      const obstacles = sheetOpen
        ? ['.hud > .footer', '.seismograph', '.tour-dock']
        : ['.hud > .footer', '.hud > .sheetbar', '.seismograph', '.tour-dock']
      for (const sel of obstacles) {
        const el = document.querySelector<HTMLElement>(sel)
        if (el && el.offsetParent !== null && el.offsetHeight > 0) obstacle = Math.min(obstacle, el.getBoundingClientRect().top - base)
      }
      if (obstacle < H) bottomEdge = Math.max(bottomEdge, H - obstacle + 18 - ringBottomReserve(W, H))
    }
    return ringGeometry(W, H, topEdge, bottomEdge)
  }

  const STILL_MS = 3000
  let still = { at: -Infinity, chords: [] as Store['fx']['chords'], ticks: [] as Store['fx']['ticks'] }
  const chord = (cx: number, cy: number, R: number, c: { a: number; b: number }, alpha: number) => {
    const [x1, y1] = pointAt(cx, cy, R, sliceAngle(c.a))
    const [x2, y2] = pointAt(cx, cy, R, sliceAngle(c.b))
    ctx.globalAlpha = alpha
    ctx.lineWidth = 0.7
    ctx.strokeStyle = colors.blue
    ctx.beginPath()
    ctx.moveTo(x1, y1)
    ctx.quadraticCurveTo(cx, cy, x2, y2)
    ctx.stroke()
  }
  const tick = (cx: number, cy: number, R: number, tk: { s: number }, alpha: number, len: number) => {
    const a = sliceAngle(tk.s)
    const [x1, y1] = pointAt(cx, cy, R - 2, a)
    const [x2, y2] = pointAt(cx, cy, R - len, a)
    ctx.globalAlpha = alpha
    ctx.lineWidth = 1.6
    ctx.strokeStyle = colors.rust
    ctx.beginPath()
    ctx.moveTo(x1, y1)
    ctx.lineTo(x2, y2)
    ctx.stroke()
  }

  // draw never leaves the loop un-armed: a throw in one frame is reported
  // (once) and the next frame is still scheduled. A hidden tab stops it; the
  // visibilitychange handler starts it again.
  function draw(t: number) {
    try {
      drawFrame(t)
    } catch (e) {
      reportClientError('lens', `ring draw failed: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      if (document.hidden) running = false
      else if (running) id = raf(draw)
    }
  }

  function drawFrame(t: number) {
    const start = performance.now()
    ease(heights, store.state.slices, reduced ? 0.03 : 0.12)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, W, H)
    const { cx, cy, R } = geometry()
    const maxAmp = R * RING_AMP
    const sec = t / 1000

    // waves: filled band from the baseline outward
    const N = 720
    ctx.beginPath()
    for (let k = 0; k <= N; k++) {
      const frac = (k / N) * SLICES
      const v = heightAt(heights, frac) / 255
      const noise = reduced ? 0 : Math.sin(frac * 0.21 + sec * 1.3) * 0.5 + Math.sin(frac * 0.57 - sec * 2.1) * 0.5
      const amp = 2 + v * maxAmp + v * R * 0.04 * noise
      const [x, y] = pointAt(cx, cy, R + Math.max(1, amp), sliceAngle(frac - 0.5))
      if (k === 0) ctx.moveTo(x, y)
      else ctx.lineTo(x, y)
    }
    for (let k = N; k >= 0; k--) {
      const [x, y] = pointAt(cx, cy, R, sliceAngle((k / N) * SLICES - 0.5))
      ctx.lineTo(x, y)
    }
    ctx.fillStyle = colors.ink
    ctx.fill()
    ctx.beginPath()
    ctx.arc(cx, cy, R, 0, Math.PI * 2)
    ctx.strokeStyle = colors.ink
    ctx.lineWidth = 1.2
    ctx.stroke()

    // fx born times are stamped by live.ts with Date.now(), so ages use the same clock.
    const now = Date.now()
    if (reduced) {
      // Reduced motion: the same lookups and discoveries, drawn still and
      // refreshed every few seconds instead of fading in and out.
      if (now - still.at >= STILL_MS) {
        still = { at: now, chords: store.fx.chords.filter(c => now - c.born < 4000), ticks: store.fx.ticks.filter(tk => now - tk.born < 4000) }
      }
      for (const c of still.chords) chord(cx, cy, R, c, 0.45)
      for (const tk of still.ticks) tick(cx, cy, R, tk, 0.9, 12)
    } else {
      // chords: lookups jumping across the keyspace
      for (const c of store.fx.chords) {
        const age = now - c.born
        if (age <= 3000) chord(cx, cy, R, c, 0.7 * (1 - age / 3000))
      }
      // ticks: torrents just discovered, pointing inward
      for (const tk of store.fx.ticks) {
        const age = now - tk.born
        if (age <= 4000) tick(cx, cy, R, tk, 1 - age / 4000, 4 + 14 * (1 - age / 4000))
      }
    }
    ctx.globalAlpha = 1

    ctx.fillStyle = colors.muted
    ctx.font = '10px "IBM Plex Mono", monospace'
    ctx.textAlign = 'center'
    ctx.fillText('0x00…', cx, cy - R - maxAmp - 14)
    ctx.fillText('0x80…', cx, cy + R + maxAmp + 22)

    if (cursor >= 0) {
      const [x1, y1] = pointAt(cx, cy, R * 0.9, sliceAngle(cursor))
      const [x2, y2] = pointAt(cx, cy, R + maxAmp + 6, sliceAngle(cursor))
      ctx.strokeStyle = colors.rust
      ctx.lineWidth = 2
      ctx.beginPath()
      ctx.moveTo(x1, y1)
      ctx.lineTo(x2, y2)
      ctx.stroke()
    }

    const hl = tools.highlight()
    const halo = tools.halo()
    if (halo) drawHalo(cx, cy, R, halo.nodes, halo.hotSlices)
    if (hl) drawHighlight(cx, cy, R, maxAmp, hl)
    const rp = tools.replay()
    if (rp) drawReplay(cx, cy, R, rp)
    const latestTick = store.fx.ticks[store.fx.ticks.length - 1]
    if (latestTick && now - latestTick.born < 180) {
      const match = store.state.feed.find(f => sliceOf(f.infohash) === latestTick.s)
      tools.playSlice(latestTick.s, 'tick', match?.size)
    } else {
      const latestChord = store.fx.chords[store.fx.chords.length - 1]
      if (latestChord && now - latestChord.born < 180) tools.playSlice(latestChord.b, 'chord')
    }

    if (performance.now() - start > 25 && ++slow === 31) resize()
  }

  function drawHalo(cx: number, cy: number, R: number, nodes: number[], hotSlices?: number[]) {
    const peak = Math.max(1, ...nodes)
    const hotSet = new Set(hotSlices ?? [])
    for (let sIdx = 0; sIdx < SLICES; sIdx++) {
      const c = nodes[sIdx] ?? 0
      if (c <= 0) continue
      const a0 = sliceAngle(sIdx - 0.5)
      const a1 = sliceAngle(sIdx + 0.5)
      const ratio = c / peak
      ctx.beginPath()
      ctx.arc(cx, cy, R - 4, a0, a1)
      ctx.strokeStyle = hotSet.has(sIdx) ? colors.rust : colors.blue
      ctx.globalAlpha = hotSet.has(sIdx) ? 0.75 : 0.14 + 0.5 * ratio
      ctx.lineWidth = hotSet.has(sIdx) ? 5 : 3
      ctx.stroke()
    }
    ctx.globalAlpha = 1
  }

  // drawHighlight marks the slice of the infohash looked up, and the slices
  // either side of it that make up its neighbourhood, plus XOR prefix bands.
  function drawHighlight(cx: number, cy: number, R: number, maxAmp: number, hl: { key: string; slice: number; radius: number }) {
    for (const band of xorBands(hl.key)) {
      const bandR = R + maxAmp + 10 + band.bits * 4
      ctx.beginPath()
      ctx.arc(cx, cy, bandR, sliceAngle(band.from - 0.5), sliceAngle(band.to - 0.5))
      ctx.strokeStyle = colors.blue
      ctx.globalAlpha = 0.18 + band.bits * 0.12
      ctx.lineWidth = 1.5
      ctx.stroke()
    }
    const outer = R + maxAmp + 8
    ctx.beginPath()
    ctx.arc(cx, cy, outer, sliceAngle(hl.slice - hl.radius - 0.5), sliceAngle(hl.slice + hl.radius + 0.5))
    ctx.arc(cx, cy, R * 0.86, sliceAngle(hl.slice + hl.radius + 0.5), sliceAngle(hl.slice - hl.radius - 0.5), true)
    ctx.closePath()
    ctx.globalAlpha = 0.2
    ctx.fillStyle = colors.rust
    ctx.fill()
    ctx.globalAlpha = 1
    const [x1, y1] = pointAt(cx, cy, R * 0.86, sliceAngle(hl.slice))
    const [x2, y2] = pointAt(cx, cy, outer, sliceAngle(hl.slice))
    ctx.strokeStyle = colors.rust
    ctx.lineWidth = 2
    ctx.beginPath()
    ctx.moveTo(x1, y1)
    ctx.lineTo(x2, y2)
    ctx.stroke()
    const [lx, ly] = pointAt(cx, cy, outer + 12, sliceAngle(hl.slice))
    ctx.fillStyle = colors.rust
    ctx.font = '10px "IBM Plex Mono", monospace'
    ctx.textAlign = 'center'
    ctx.fillText(`0x${hl.key.slice(0, 4)}…`, lx, ly)
  }

  // drawReplay draws a recent lookup, hop by hop (or all at once with reduced
  // motion): where each query landed on the ring, joined in order, converging
  // on the target slice. Only slice numbers are involved.
  function drawReplay(cx: number, cy: number, R: number, rp: { trace: LookupTrace; start: number }) {
    const elapsed = performance.now() - rp.start
    const shown = hopsShown(rp.trace, elapsed, reduced)
    const pts = rp.trace.hops.slice(0, shown).map(hop => pointAt(cx, cy, R, sliceAngle(hop.slice)))
    ctx.strokeStyle = colors.blue
    ctx.lineWidth = 1.6
    ctx.globalAlpha = 0.85
    for (let i = 1; i < pts.length; i++) {
      const a = pts[i - 1] as [number, number], b = pts[i] as [number, number]
      ctx.beginPath()
      ctx.moveTo(a[0], a[1])
      ctx.quadraticCurveTo(cx, cy, b[0], b[1])
      ctx.stroke()
    }
    ctx.font = '9px "IBM Plex Mono", monospace'
    ctx.textAlign = 'center'
    pts.forEach(([x, y], i) => {
      const hop = rp.trace.hops[i]
      ctx.beginPath()
      ctx.arc(x, y, 3.5, 0, Math.PI * 2)
      if (hop?.ok) { ctx.fillStyle = colors.blue; ctx.fill() } else { ctx.lineWidth = 1.2; ctx.stroke() }
      const [tx, ty] = pointAt(cx, cy, R - 14, sliceAngle(hop?.slice ?? 0))
      ctx.fillStyle = colors.ink
      ctx.fillText(String(i + 1), tx, ty + 3)
    })
    // The target: a ring in rust, pulsing once the path has arrived.
    const [tx, ty] = pointAt(cx, cy, R, sliceAngle(rp.trace.target))
    const pulse = reduced || replayDone(rp.trace, elapsed) ? 0 : 3 * Math.sin(elapsed / 160)
    ctx.strokeStyle = colors.rust
    ctx.lineWidth = 2
    ctx.beginPath()
    ctx.arc(tx, ty, 7 + pulse, 0, Math.PI * 2)
    ctx.stroke()
    ctx.globalAlpha = 1
  }

  // saveImage composes the ring as drawn (waves, any highlight or replay)
  // with the headline numbers into a PNG and downloads it. Nothing leaves the browser.
  async function saveImage() {
    const { cx, cy, R } = geometry()
    const half = Math.round((R + R * RING_AMP + 34) * dpr)
    const sq = document.createElement('canvas')
    sq.width = sq.height = half * 2
    const sctx = sq.getContext('2d')
    if (!sctx) return
    sctx.drawImage(canvas, Math.round(half - cx * dpr), Math.round(half - cy * dpr))
    const hl = tools.highlight()
    const img = renderImage({ canvas: sq, crop: { cx: half, cy: half, half }, kpi: store.state.kpi, at: new Date(),
      colors: { bg: cssVar('--bg') || '#f4f1ea', ink: colors.ink, muted: colors.muted, rust: colors.rust },
      note: hl ? `slice ${hl.slice} of 360 highlighted (0x${hl.key.slice(0, 4)}…)` : undefined })
    if (img) await download(img, fileName(new Date()))
  }

  const sliceText = (s: number) => {
    const [lo, hi] = sliceRange(s)
    return `0x${lo}…–0x${hi}…  ·  ${activityLabel(heights[s] ?? 0)}`
  }
  const onMove = (e: PointerEvent) => {
    const r = canvas.getBoundingClientRect()
    const { cx, cy, R } = geometry()
    const x = e.clientX - r.left - cx
    const y = e.clientY - r.top - cy
    const d = Math.hypot(x, y)
    if (d < R * 0.85 || d > R * 1.4) { tip.hidden = true; return }
    tip.textContent = sliceText(angleToSlice(Math.atan2(y, x)))
    tip.hidden = false
    placeTip(tip, e.clientX, e.clientY)
  }
  // Keyboard: ←/↓ and →/↑ step a slice (PageUp/PageDown ten), Home/End jump
  // to the ends of the keyspace, Escape clears.
  const onKey = (e: KeyboardEvent) => {
    const step: Record<string, number> = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1, PageUp: 10, PageDown: -10 }
    if (e.ctrlKey || e.metaKey || e.altKey) return
    let next = cursor
    const by = step[e.key]
    if (by !== undefined) {
      if (cursor < 0) next = by > 0 ? 0 : SLICES - 1
      else next = (((cursor + by) % SLICES) + SLICES) % SLICES
    } else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = SLICES - 1
    else if (e.key === 'Escape' && cursor >= 0) { next = -1 }
    else return
    e.preventDefault()
    cursor = next
    if (cursor < 0) { tip.hidden = true; sliceLive.textContent = ''; return }
    const text = sliceText(cursor)
    sliceLive.textContent = text
    tip.textContent = text
    tip.hidden = false
    const r = canvas.getBoundingClientRect()
    const { cx, cy, R } = geometry()
    const [px, py] = pointAt(cx, cy, R * 1.1, sliceAngle(cursor))
    placeTip(tip, r.left + px, r.top + py)
  }
  const onBlur = () => { cursor = -1; tip.hidden = true }
  const onVis = () => {
    if (document.hidden) { running = false; caf(id) }
    else if (!running) { running = true; id = raf(draw) }
  }
  const ro = new ResizeObserver(resize)
  ro.observe(root)
  canvas.addEventListener('pointermove', onMove)
  canvas.addEventListener('pointerleave', () => { tip.hidden = true })
  canvas.addEventListener('keydown', onKey)
  canvas.addEventListener('blur', onBlur)
  document.addEventListener('visibilitychange', onVis)
  window.addEventListener('themechange', readColors)
  readColors()
  resize()
  id = raf(draw)

  return {
    key: () => tools.key(),
    apply(k) { if (k !== tools.key()) tools.setKey(k, { quiet: true }) },
    destroy() {
      tools.destroy()
      clearInterval(weatherTimer)
      running = false
      caf(id)
      ro.disconnect()
      document.removeEventListener('visibilitychange', onVis)
      window.removeEventListener('themechange', readColors)
      window.removeEventListener('settingschange', onSettingsChange)
      motion.removeEventListener('change', onMotion)
      weatherBtn.remove()
      topBar.remove()
      canvas.remove()
      tip.remove()
      sliceLive.remove()
    },
  }
}
