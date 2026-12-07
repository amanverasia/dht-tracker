import { bytes, clip, count } from '../format'
import { download, stamp } from './image'
import { SLICES, sliceAngle } from './ring-math'

export const SPECIMEN_W = 900
export const SPECIMEN_H = 520

export interface SpecimenData {
  key: string
  slice: number
  phrase?: string
  nodes: number[]
  nodesNear: number
  totalNodes: number
  torrentName?: string
  masked?: boolean
  size?: number
  seeders?: number
  leechers?: number
  at: Date
  colors: { bg: string; ink: string; muted: string; rust: string; blue: string; hair: string }
}

export function specimenFileName(key: string, d: Date): string {
  return `dht-specimen-${key.slice(0, 8)}-${d.toISOString().slice(0, 10)}.png`
}

export function drawSpecimen(ctx: CanvasRenderingContext2D, src: SpecimenData) {
  const { colors: c } = src
  ctx.fillStyle = c.bg
  ctx.fillRect(0, 0, SPECIMEN_W, SPECIMEN_H)

  ctx.strokeStyle = c.hair
  ctx.lineWidth = 1.5
  ctx.strokeRect(18, 18, SPECIMEN_W - 36, SPECIMEN_H - 36)

  // Left: miniature 360-slice keyspace ring showing node density and the pinned slice.
  const cx = 215
  const cy = 270
  const inner = 92
  const outerMax = 152
  const maxSlice = Math.max(1, ...src.nodes)

  for (let s = 0; s < SLICES; s++) {
    const a = sliceAngle(s)
    const v = src.nodes[s] ?? 0
    const len = inner + (v / maxSlice) * (outerMax - inner)
    const dist = Math.min(Math.abs(s - src.slice), SLICES - Math.abs(s - src.slice))
    ctx.strokeStyle = dist === 0 ? c.rust : dist <= 2 ? c.blue : c.hair
    ctx.lineWidth = dist <= 2 ? 2.2 : 1.1
    ctx.beginPath()
    ctx.moveTo(cx + Math.cos(a) * inner, cy + Math.sin(a) * inner)
    ctx.lineTo(cx + Math.cos(a) * Math.max(len, inner + (dist <= 2 ? 18 : 2)), cy + Math.sin(a) * Math.max(len, inner + (dist <= 2 ? 18 : 2)))
    ctx.stroke()
  }

  const targetAngle = sliceAngle(src.slice)
  const pinR = outerMax + 12
  ctx.strokeStyle = c.rust
  ctx.lineWidth = 2.4
  ctx.beginPath()
  ctx.moveTo(cx + Math.cos(targetAngle) * (inner - 14), cy + Math.sin(targetAngle) * (inner - 14))
  ctx.lineTo(cx + Math.cos(targetAngle) * pinR, cy + Math.sin(targetAngle) * pinR)
  ctx.stroke()

  ctx.fillStyle = c.rust
  ctx.beginPath()
  ctx.arc(cx + Math.cos(targetAngle) * pinR, cy + Math.sin(targetAngle) * pinR, 5, 0, Math.PI * 2)
  ctx.fill()

  ctx.textAlign = 'center'
  ctx.fillStyle = c.ink
  ctx.font = '600 22px "IBM Plex Mono", monospace'
  ctx.fillText(`SLICE ${src.slice}`, cx, cy - 4)
  ctx.fillStyle = c.muted
  ctx.font = '13px "IBM Plex Mono", monospace'
  ctx.fillText(`of ${SLICES} · 0x${src.key.slice(0, 4)}…`, cx, cy + 20)

  // Right: specimen metadata card.
  const x = 420
  ctx.textAlign = 'left'
  ctx.fillStyle = c.muted
  ctx.font = '13px "IBM Plex Mono", monospace'
  ctx.fillText('ESTUDELY · KEYSPACE SPECIMEN', x, 64)

  ctx.fillStyle = c.ink
  ctx.font = '600 30px "Source Serif 4 Variable", Georgia, serif'
  ctx.fillText(src.phrase ? `“${clip(src.phrase, 24)}”` : 'DHT Infohash Coordinate', x, 108)

  ctx.fillStyle = c.muted
  ctx.font = '12px "IBM Plex Mono", monospace'
  ctx.fillText(src.phrase ? 'SHA-1 KEYSPACE HASH (160-BIT)' : '160-BIT INFOHASH', x, 148)
  ctx.fillStyle = c.ink
  ctx.font = '500 18px "IBM Plex Mono", monospace'
  ctx.fillText(src.key.slice(0, 20), x, 174)
  ctx.fillText(src.key.slice(20, 40), x, 198)

  const sharePct = src.totalNodes > 0 ? ((src.nodesNear / src.totalNodes) * 100).toFixed(2) : '0.00'
  const stats: [string, string][] = [
    ['NEIGHBOURHOOD (±2 SLICES)', `${count(src.nodesNear)} alive nodes (${sharePct}%)`],
    ['OBSERVATORY STATUS', src.masked
      ? 'Present in window (title masked)'
      : src.torrentName
        ? clip(src.torrentName, 36)
        : 'Unindexed coordinate in live keyspace'],
  ]
  if (!src.masked && src.torrentName && src.size !== undefined) {
    stats.push(['SWARM ESTIMATE', `${bytes(src.size)} · ${count(src.seeders ?? 0)} seeders · ${count(src.leechers ?? 0)} leechers`])
  }

  stats.forEach(([label, val], idx) => {
    const y = 250 + idx * 62
    ctx.fillStyle = c.muted
    ctx.font = '12px "IBM Plex Mono", monospace'
    ctx.fillText(label, x, y)
    ctx.fillStyle = c.ink
    ctx.font = '500 17px "IBM Plex Mono", monospace'
    ctx.fillText(val, x, y + 24)
  })

  ctx.fillStyle = c.muted
  ctx.font = '13px "IBM Plex Mono", monospace'
  ctx.fillText(stamp(src.at), x, 448)
  ctx.fillStyle = c.rust
  ctx.fillText(`dht-tracker.esdy.cc/#key=${src.key}`, x, 474)
}

export function renderSpecimen(
  src: SpecimenData,
  make: () => HTMLCanvasElement = () => document.createElement('canvas'),
): HTMLCanvasElement | undefined {
  const cv = make()
  cv.width = SPECIMEN_W
  cv.height = SPECIMEN_H
  const ctx = cv.getContext('2d')
  if (!ctx) return undefined
  drawSpecimen(ctx, src)
  return cv
}

export async function downloadSpecimen(data: SpecimenData): Promise<boolean> {
  const cv = renderSpecimen(data)
  if (!cv) return false
  return download(cv, specimenFileName(data.key, data.at))
}
