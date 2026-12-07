import { getSettings, type TimeFormat } from './settings'

// scaled writes n with one decimal in the largest unit (of 1000) it reaches.
// The unit is chosen after rounding, so 999,960 is "1.0M", not "1000.0k".
function scaled(n: number, units: string[], sep: string, base: string): string {
  if (Math.round(n) < 1000) return `${Math.round(n)}${base}`
  let v = n / 1000
  let i = 0
  while (Number(v.toFixed(1)) >= 1000 && i < units.length - 1) { v /= 1000; i++ }
  return `${v.toFixed(1)}${sep}${units[i]}`
}

export function bytes(n: number): string {
  return scaled(n, ['kB', 'MB', 'GB', 'TB', 'PB'], ' ', ' B')
}

export function count(n: number): string {
  return scaled(n, ['k', 'M', 'B', 'T'], '', '')
}

// plural writes a count with its noun: 1 file, 2 files, 1.5k files.
export function plural(n: number, one: string, many = one + 's'): string {
  return `${count(n)} ${n === 1 ? one : many}`
}

export function clip(s: string, max: number): string {
  return s.length > max ? `${s.slice(0, Math.max(1, max - 1))}…` : s
}

export function pct(x: number): string {
  return `${Math.round(x * 100)}%`
}

const pad2 = (n: number) => String(n).padStart(2, '0')

export function formatTimestamp(unixSec: number, fmt: TimeFormat = getSettings().timeFormat, nowMs: number = Date.now()): string {
  if (fmt === 'unix') return String(Math.floor(unixSec))
  const d = new Date(unixSec * 1000)
  if (fmt === 'utc') return `${pad2(d.getUTCHours())}:${pad2(d.getUTCMinutes())} UTC`
  if (fmt === 'datetime') return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (fmt === 'swatch') {
    const secs = ((unixSec + 3600) % 86400 + 86400) % 86400
    const beats = (secs / 86.4).toFixed(2).padStart(6, '0')
    return `@${beats}`
  }
  const s = Math.floor(nowMs / 1000 - unixSec)
  if (s <= 0) return 'just now'
  if (s < 60) return `${s}s ago`
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}

export function ago(unixSec: number, nowMs: number = Date.now()): string {
  return formatTimestamp(unixSec, getSettings().timeFormat, nowMs)
}

export function magnet(ih: string, name: string, masked: boolean): string {
  const base = `magnet:?xt=urn:btih:${ih}`
  return masked ? base : `${base}&dn=${encodeURIComponent(name)}`
}

const hex4 = (v: number) => v.toString(16).padStart(4, '0')

// sliceRange gives the top-16-bit ID range of ring slice s (see Go agg.Slice).
export function sliceRange(s: number): [string, string] {
  const lo = Math.ceil((s * 65536) / 360)
  const hi = Math.ceil(((s + 1) * 65536) / 360) - 1
  return [hex4(lo), hex4(hi)]
}

// swarmUnknown is true when the server has no scrape for a torrent, so its
// seeders and leechers are not numbers worth showing. A missing flag (an
// older server) means the numbers are real.
export const swarmUnknown = (t: { scraped?: boolean }): boolean => t.scraped === false
export const SWARM_UNKNOWN = 'swarm size unknown'

// duration writes a span of seconds as its two largest units: 45s, 12m,
// 3h 20m, 2d 5h.
export function duration(secs: number): string {
  const s = Math.max(0, Math.floor(secs))
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m`
  if (s < 86400) { const m = Math.floor((s % 3600) / 60); return m ? `${Math.floor(s / 3600)}h ${m}m` : `${Math.floor(s / 3600)}h` }
  const hr = Math.floor((s % 86400) / 3600)
  return hr ? `${Math.floor(s / 86400)}d ${hr}h` : `${Math.floor(s / 86400)}d`
}
