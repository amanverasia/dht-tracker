import { h } from '../dom'
import { count, pct } from '../format'
import { download, stamp } from '../lenses/image'
import type { Store } from '../store'
import { cssVar } from '../theme'

const MAX_SAMPLES = 180
const CHANNELS = [
  { key: 'qps', label: 'QPS', colorVar: '--ink', fallback: '#1c1b19', fmt: (v: number) => count(v) },
  { key: 'disc', label: 'DISC/s', colorVar: '--rust', fallback: '#c2410c', fmt: (v: number) => v.toFixed(1) },
  { key: 'resp', label: 'RESP%', colorVar: '--blue', fallback: '#2b4c7e', fmt: (v: number) => pct(v / 100) },
  { key: 'fail', label: 'FAIL/h', colorVar: '--cat3', fallback: '#5b7f5e', fmt: (v: number) => count(v) },
] as const

type Sample = { at: number; qps: number; disc: number; resp: number; fail: number }

export interface SeismographHandle {
  el: HTMLElement
  destroy(): void
}

export function mountSeismograph(
  host: HTMLElement,
  store: Store,
  opts: { onClose: () => void },
): SeismographHandle {
  const samples: Sample[] = []
  let paused = false

  const sampleNow = () => {
    if (paused) return
    const kpi = store.state.kpi
    const discPt = store.state.spark.discovered[store.state.spark.discovered.length - 1]
    samples.push({
      at: store.state.at || Math.floor(Date.now() / 1000),
      qps: kpi.queriesPerSec,
      disc: discPt?.v ?? 0,
      resp: kpi.responseRate * 100,
      fail: kpi.funnel.failed,
    })
    if (samples.length > MAX_SAMPLES) samples.splice(0, samples.length - MAX_SAMPLES)
  }

  // Seed initial points from existing sparkline history so the strip is immediately expressive.
  const qHist = store.state.spark.queries
  const dHist = store.state.spark.discovered
  const rHist = store.state.spark.responseRate
  const seedN = Math.min(MAX_SAMPLES, Math.max(qHist.length, dHist.length, rHist.length))
  for (let i = 0; i < seedN; i++) {
    samples.push({
      at: qHist[i]?.t ?? dHist[i]?.t ?? 0,
      qps: qHist[i]?.v ?? store.state.kpi.queriesPerSec,
      disc: dHist[i]?.v ?? 0,
      resp: (rHist[i]?.v ?? store.state.kpi.responseRate) * 100,
      fail: store.state.kpi.funnel.failed,
    })
  }
  if (!samples.length) sampleNow()

  const pauseBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Pause')
  const tearBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Tear off strip')
  const closeBtn = h('button', { type: 'button', class: 'btn-inline', 'aria-label': 'Close seismograph' }, '×')
  const readout = h('span', { class: 'label seismo-readout' })
  const canvas = h('canvas', { class: 'seismo-canvas', 'aria-label': 'Live 4-channel DHT seismograph traces' })

  const el = h('section', { class: 'seismograph panel', 'aria-label': 'Live seismograph' },
    h('div', { class: 'seismo-head' },
      h('span', { class: 'seismo-title' }, 'SEISMOGRAPH · 4-CH'),
      readout,
      h('div', { class: 'seismo-actions' }, pauseBtn, tearBtn, closeBtn),
    ),
    canvas,
  )
  host.append(el)

  const paintOn = (ctx: CanvasRenderingContext2D, W: number, H: number, withFooter = false) => {
    const bg = cssVar('--panel') || cssVar('--paper') || '#faf8f3'
    const hair = cssVar('--hair') || '#d8d2c4'
    const muted = cssVar('--muted') || '#6b675e'
    ctx.fillStyle = bg
    ctx.fillRect(0, 0, W, H)

    const bodyH = withFooter ? H - 28 : H
    const bandH = bodyH / CHANNELS.length
    const labelW = 92
    const traceW = Math.max(40, W - labelW - 10)

    // Paper-drum vertical grid marks every 30 samples.
    ctx.strokeStyle = hair
    ctx.lineWidth = 1
    ctx.globalAlpha = 0.55
    for (let i = 0; i <= MAX_SAMPLES; i += 30) {
      const x = labelW + (i / MAX_SAMPLES) * traceW
      ctx.beginPath()
      ctx.moveTo(x, 0)
      ctx.lineTo(x, bodyH)
      ctx.stroke()
    }
    ctx.globalAlpha = 1

    CHANNELS.forEach((ch, idx) => {
      const y0 = idx * bandH
      const color = cssVar(ch.colorVar) || ch.fallback
      if (idx > 0) {
        ctx.strokeStyle = hair
        ctx.beginPath()
        ctx.moveTo(0, y0)
        ctx.lineTo(W, y0)
        ctx.stroke()
      }

      const vals = samples.map(s => s[ch.key])
      const last = vals[vals.length - 1] ?? 0
      const lo = Math.min(...vals)
      const hi = Math.max(...vals)
      const span = Math.max(1e-6, hi - lo)

      ctx.fillStyle = color
      ctx.font = '500 10px "IBM Plex Mono", monospace'
      ctx.textAlign = 'left'
      ctx.textBaseline = 'middle'
      ctx.fillText(`${ch.label} ${ch.fmt(last)}`, 8, y0 + bandH / 2)

      if (vals.length < 2) return
      ctx.strokeStyle = color
      ctx.lineWidth = 1.4
      ctx.beginPath()
      vals.forEach((v, j) => {
        const x = labelW + traceW - ((vals.length - 1 - j) / Math.max(1, MAX_SAMPLES - 1)) * traceW
        const norm = hi === lo ? 0.5 : (v - lo) / span
        const y = y0 + bandH - 4 - norm * (bandH - 8)
        if (j === 0) ctx.moveTo(x, y)
        else ctx.lineTo(x, y)
      })
      ctx.stroke()
    })

    if (withFooter) {
      ctx.fillStyle = muted
      ctx.font = '11px "IBM Plex Mono", monospace'
      ctx.textAlign = 'left'
      ctx.textBaseline = 'middle'
      ctx.fillText(`ESTUDELY · DHT SEISMOGRAPH STRIP · ${stamp(new Date())}`, 10, H - 14)
      ctx.textAlign = 'right'
      ctx.fillText('dht-tracker.esdy.cc', W - 10, H - 14)
    }
  }

  const draw = () => {
    const last = samples[samples.length - 1]
    if (last) {
      readout.textContent = `${count(last.qps)} q/s · ${last.disc.toFixed(1)} disc/s · ${pct(last.resp / 100)} resp`
    }
    const W = Math.max(320, el.clientWidth - 20)
    const H = 96
    const dpr = Math.min(2, window.devicePixelRatio || 1)
    if (canvas.width !== Math.round(W * dpr) || canvas.height !== Math.round(H * dpr)) {
      canvas.width = Math.round(W * dpr)
      canvas.height = Math.round(H * dpr)
      canvas.style.width = `${W}px`
      canvas.style.height = `${H}px`
    }
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    paintOn(ctx, W, H, false)
  }

  pauseBtn.addEventListener('click', () => {
    paused = !paused
    pauseBtn.textContent = paused ? 'Resume' : 'Pause'
    draw()
  })

  tearBtn.addEventListener('click', () => {
    const out = document.createElement('canvas')
    out.width = 1100
    out.height = 240
    const ctx = out.getContext('2d')
    if (!ctx) return
    paintOn(ctx, 1100, 240, true)
    void download(out, `dht-seismograph-${new Date().toISOString().slice(0, 16).replace(':', '')}Z.png`)
  })

  closeBtn.addEventListener('click', () => opts.onClose())

  const onTheme = () => draw()
  window.addEventListener('themechange', onTheme)
  const unsub = store.subscribe(() => { sampleNow(); draw() })
  const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(() => draw()) : null
  ro?.observe(el)
  draw()

  return {
    el,
    destroy() {
      unsub()
      ro?.disconnect()
      window.removeEventListener('themechange', onTheme)
      el.remove()
    },
  }
}
