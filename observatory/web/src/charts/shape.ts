import { alpha2ToNumeric } from 'i18n-iso-countries'
import type { Bucket, Series } from '../types'

// seriesRows flattens series into long-format rows for Plot, renaming metrics
// through labels where given.
export function seriesRows(series: Series[], labels: Record<string, string> = {}): { t: Date; v: number; s: string }[] {
  return series.flatMap(s => s.points.map(p => ({ t: new Date(p.t * 1000), v: p.v, s: labels[s.metric] ?? s.metric })))
}

// sumSeries adds series point by point (matching timestamps) into one
// series named metric, e.g. every metadata_failed.* reason into one total.
export function sumSeries(series: Series[], metric: string): Series {
  const by = new Map<number, number>()
  for (const s of series) for (const p of s.points) by.set(p.t, (by.get(p.t) ?? 0) + p.v)
  return { metric, points: [...by].sort((a, b) => a[0] - b[0]).map(([t, v]) => ({ t, v })) }
}

// countryValues maps alpha-2 country buckets to ISO 3166 numeric codes, the
// feature ids in world-atlas (three digits, zero-padded, e.g. "004").
// Unknown ("??") and the "other" rollup are dropped.
export function countryValues(cs: Bucket[] | undefined): Map<string, number> {
  const m = new Map<string, number>()
  for (const b of cs ?? []) {
    if (b.key === '??' || b.key === 'other') continue
    const num = alpha2ToNumeric(b.key)
    if (num) m.set(num, b.count)
  }
  return m
}

export function countryAlpha2ByNumeric(cs: Bucket[] | undefined): Map<string, string> {
  const m = new Map<string, string>()
  for (const b of cs ?? []) {
    if (b.key === '??' || b.key === 'other') continue
    const num = alpha2ToNumeric(b.key)
    if (num) m.set(num, b.key.toUpperCase())
  }
  return m
}

// orderedBuckets keeps the server's order (histogram buckets are already
// sorted low to high).
export function orderedBuckets(b: Bucket[] | undefined): { key: string; count: number }[] {
  return (b ?? []).map(x => ({ key: x.key, count: x.count }))
}

// barRows shapes ranked buckets for a horizontal bar chart. Each row gets a
// unique id for the band scale, so two buckets that share a label (two
// networks run by the same AS org, say) stay two bars.
export function barRows(buckets: Bucket[] | undefined, n: number): { id: string; label: string; count: number }[] {
  return (buckets ?? []).slice(0, n).map((b, i) => ({ id: String(i), label: b.label || b.key, count: b.count }))
}

export const GRID_MIN = 420
export const GRID_GAP = 24

// columnWidth mirrors the stats view grid (repeat(auto-fill, minmax(min(100%,
// 420px), 1fr)) with a 24 px gap) and returns one column's width, so charts
// are drawn at the size they are shown.
export function columnWidth(gridWidth: number): number {
  if (gridWidth <= GRID_MIN) return Math.max(1, gridWidth)
  const cols = Math.max(1, Math.floor((gridWidth + GRID_GAP) / (GRID_MIN + GRID_GAP)))
  return Math.floor((gridWidth - (cols - 1) * GRID_GAP) / cols)
}

// shortLabel trims axis labels to max characters with an ellipsis, so long
// names (AS organisations, cities) fit the chart margin instead of clipping.
export function shortLabel(s: string, max = 22): string {
  const chars = [...s]
  return chars.length <= max ? s : chars.slice(0, max - 1).join('').trimEnd() + '…'
}

// restartTimes finds crawler restarts in the uptime_s series: a restart is
// any point whose uptime fell, or grew by clearly less than the time that
// passed (a restart hidden in a gap). The restart moment is t − uptime. The
// very first start is not a restart.
export function restartTimes(uptime: Series | undefined): Date[] {
  const out: Date[] = []
  const pts = uptime?.points ?? []
  for (let i = 1; i < pts.length; i++) {
    const prev = pts[i - 1], cur = pts[i]
    if (!prev || !cur) continue
    if (cur.v < prev.v || (cur.t - prev.t) - (cur.v - prev.v) > 120) out.push(new Date(Math.round(cur.t - cur.v) * 1000))
  }
  return out
}

// breakGaps inserts a NaN point wherever a series skips more than twice its
// usual sampling interval (the crawler was down), so a line or area breaks
// there instead of inventing data across the gap. Rows come back grouped
// by series, each in time order.
export function breakGaps<R extends { t: Date; v: number; s: string }>(rows: R[]): R[] {
  const by = new Map<string, R[]>()
  for (const r of rows) {
    const list = by.get(r.s)
    if (list) list.push(r); else by.set(r.s, [r])
  }
  const out: R[] = []
  for (const list of by.values()) {
    list.sort((a, b) => +a.t - +b.t)
    const steps: number[] = []
    for (let i = 1; i < list.length; i++) {
      const a = list[i - 1], b = list[i]
      if (!a || !b) continue
      const gap = +b.t - +a.t
      if (gap > 0) steps.push(gap)
    }
    steps.sort((a, b) => a - b)
    const step = steps[Math.floor(steps.length / 2)] ?? 0
    list.forEach((r, i) => {
      const before = list[i - 1]
      if (before && step > 0 && +r.t - +before.t > 2 * step) out.push({ ...r, t: new Date((+before.t + +r.t) / 2), v: NaN })
      out.push(r)
    })
  }
  return out
}
