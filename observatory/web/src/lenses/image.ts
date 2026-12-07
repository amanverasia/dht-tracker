import { bytes, count } from '../format'
import type { KPI } from '../types'

// Save image: the ring as it is on screen, with a title, the time and the
// headline numbers, composed on an offscreen canvas and downloaded as a PNG.
// Everything happens in the browser; nothing is uploaded or rendered on the
// server. (The CSP allows no blob: images, so nothing is ever loaded back
// from an object URL; it is only used as a download link.)

export interface ImageSource {
  canvas: CanvasImageSource
  // cx, cy, half: the square to crop, in the source canvas's own pixels.
  crop: { cx: number; cy: number; half: number }
  kpi: KPI
  at: Date
  colors: { bg: string; ink: string; muted: string; rust: string }
  // note is an extra line, such as the infohash slice being highlighted.
  note?: string
}

export const IMAGE_W = 1200
export const IMAGE_H = 760

// stamp writes a time as 2026-11-24 15:12 UTC.
export const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} ${d.toISOString().slice(11, 16)} UTC`

// fileName is the download's name: dht-observatory-2026-11-24T1512Z.png.
export const fileName = (d: Date) => `dht-observatory-${d.toISOString().slice(0, 16).replace(':', '')}Z.png`

// draw paints the image onto ctx (IMAGE_W by IMAGE_H).
export function draw(ctx: CanvasRenderingContext2D, src: ImageSource) {
  const { colors: c, kpi, crop } = src
  ctx.fillStyle = c.bg
  ctx.fillRect(0, 0, IMAGE_W, IMAGE_H)
  const size = 680
  ctx.drawImage(src.canvas, crop.cx - crop.half, crop.cy - crop.half, crop.half * 2, crop.half * 2, 40, 40, size, size)
  const x = 780
  ctx.textAlign = 'left'
  ctx.fillStyle = c.muted
  ctx.font = '16px "IBM Plex Mono", monospace'
  ctx.fillText('ESTUDELY', x, 84)
  ctx.fillStyle = c.ink
  ctx.font = '600 38px "Source Serif 4 Variable", Georgia, serif'
  ctx.fillText('DHT Tracker', x, 128)
  ctx.font = '15px "IBM Plex Mono", monospace'
  ctx.fillStyle = c.muted
  ctx.fillText('The BitTorrent Mainline DHT keyspace,', x, 166)
  ctx.fillText('one ring: waves are crawl activity.', x, 188)
  const rows: [string, string][] = [
    ['nodes alive', count(kpi.nodesAlive)],
    ['torrents · 48h', count(kpi.torrentsInWindow)],
    ['bytes indexed', bytes(kpi.bytesIndexed)],
    ['queries / s', count(kpi.queriesPerSec)],
  ]
  rows.forEach(([label, value], i) => {
    const y = 270 + i * 82
    ctx.fillStyle = c.muted
    ctx.font = '14px "IBM Plex Mono", monospace'
    ctx.fillText(label.toUpperCase(), x, y)
    ctx.fillStyle = c.ink
    ctx.font = '500 40px "IBM Plex Mono", monospace'
    ctx.fillText(value, x, y + 40)
  })
  ctx.fillStyle = c.muted
  ctx.font = '14px "IBM Plex Mono", monospace'
  ctx.fillText(stamp(src.at), x, 640)
  if (src.note) ctx.fillText(src.note, x, 664)
  ctx.fillStyle = c.rust
  ctx.fillText('dht-tracker.esdy.cc', x, 700)
}

// render makes the image on a new canvas, or undefined when the browser
// offers no 2D canvas.
export function render(src: ImageSource, make: () => HTMLCanvasElement = () => document.createElement('canvas')): HTMLCanvasElement | undefined {
  const cv = make()
  cv.width = IMAGE_W
  cv.height = IMAGE_H
  const ctx = cv.getContext('2d')
  if (!ctx) return undefined
  draw(ctx, src)
  return cv
}

// download saves the canvas as a PNG through a temporary link. It reports
// whether a file was handed to the browser.
export function download(cv: HTMLCanvasElement, name: string): Promise<boolean> {
  return new Promise(resolve => {
    cv.toBlob(blob => {
      if (!blob) { resolve(false); return }
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = name
      document.body.append(a)
      a.click()
      a.remove()
      setTimeout(() => URL.revokeObjectURL(url), 10_000)
      resolve(true)
    }, 'image/png')
  })
}
