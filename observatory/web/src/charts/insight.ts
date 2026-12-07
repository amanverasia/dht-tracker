import type { Bucket, CategoryHour, HistoryPoint } from '../types'

// Data shaping for the Trends and Torrents figures. Pure functions: no DOM,
// no Plot, so they are cheap to test and stay out of the first-load chunk.

type Row = { t: Date; v: number; s: string }

// snapshotIndex finds the snapshot a time means: the newest at or before it,
// the oldest when it is earlier than all, the newest when none is asked for.
export function snapshotIndex(times: number[], at: number | undefined): number {
  if (!times.length) return -1
  if (at === undefined) return times.length - 1
  let lo = 0
  for (let i = 0; i < times.length; i++) if ((times[i] ?? 0) <= at) lo = i
  return lo
}

export interface BucketDelta {
  key: string
  label: string
  count: number
  prevCount: number
  pctDelta: number | null
}

// bucketDeltas compares current buckets against an earlier snapshot (~24h ago).
export function bucketDeltas(cur: Bucket[] | undefined, prev: Bucket[] | undefined, n = 15): BucketDelta[] {
  const prevMap = new Map((prev ?? []).map(b => [b.key, b.count]))
  return (cur ?? [])
    .filter(b => b.key !== 'other' && b.key !== '??')
    .slice(0, n)
    .map(b => {
      const p = prevMap.get(b.key) ?? 0
      const pctDelta = p > 0 ? ((b.count - p) / p) * 100 : null
      return { key: b.key, label: b.label || b.key, count: b.count, prevCount: p, pctDelta }
    })
}

export interface Rising { word: string; now: number; was: number; delta: number }

const share = (bs: Bucket[] | undefined) => {
  const total = (bs ?? []).reduce((s, b) => s + b.count, 0)
  return new Map((bs ?? []).map(b => [b.key, total ? b.count / total : 0]))
}

// risingWords ranks the words whose share of the trending list grew most
// from an earlier snapshot to the latest one. A word absent earlier counts
// from zero. The lists are the server's trending words, which already leave
// out adult and hidden titles.
export function risingWords(latest: Bucket[] | undefined, earlier: Bucket[] | undefined, n = 15): Rising[] {
  const now = share(latest), was = share(earlier)
  return [...now].map(([word, v]) => ({ word, now: v, was: was.get(word) ?? 0, delta: v - (was.get(word) ?? 0) }))
    .filter(r => r.delta > 0)
    .sort((a, b) => b.delta - a.delta || a.word.localeCompare(b.word))
    .slice(0, n)
}

// clientShareRows turns the snapshot series into each client's share of alive
// nodes over time: the n most common clients, and everything else as "other".
export function clientShareRows(points: HistoryPoint[], n = 7): Row[] {
  const totals = new Map<string, number>()
  for (const p of points) for (const b of p.clients) if (b.key !== 'other') totals.set(b.key, (totals.get(b.key) ?? 0) + b.count)
  const top = [...totals].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, n).map(([k]) => k)
  const rows: Row[] = []
  for (const p of points) {
    const sum = p.clients.reduce((s, b) => s + b.count, 0)
    if (!sum) continue
    const t = new Date(p.at * 1000)
    let rest = 0
    const by = new Map(p.clients.map(b => [b.key, b.count]))
    for (const b of p.clients) if (!top.includes(b.key)) rest += b.count
    for (const k of top) rows.push({ t, v: (by.get(k) ?? 0) / sum, s: k })
    rows.push({ t, v: rest / sum, s: 'other' })
  }
  return rows
}

export interface DayNightCell { hour: number; country: string; mean: number; rel: number }
export interface DayNight { countries: string[]; names: Record<string, string>; cells: DayNightCell[]; samples: number }

// dayNight averages alive nodes per UTC hour of day for the busiest
// countries. rel scales each country to its own busiest hour (0 to 1), so a
// country's daily rhythm shows whatever its size; an hour with no snapshot is NaN.
export function dayNight(points: HistoryPoint[], n = 12): DayNight {
  const sums = new Map<string, number[]>()
  const names: Record<string, string> = {}
  const seen = new Array<number>(24).fill(0)
  for (const p of points) {
    const hour = new Date(p.at * 1000).getUTCHours()
    seen[hour] = (seen[hour] ?? 0) + 1
    for (const b of p.countries) {
      if (b.key === 'other' || b.key === '??') continue
      if (b.label && !names[b.key]) names[b.key] = b.label
      const row = sums.get(b.key) ?? new Array<number>(24).fill(0)
      row[hour] = (row[hour] ?? 0) + b.count
      sums.set(b.key, row)
    }
  }
  const mean = (row: number[], h: number) => ((seen[h] ?? 0) ? (row[h] ?? 0) / (seen[h] ?? 1) : Number.NaN)
  const countries = [...sums].map(([k, row]) => [k, row.reduce((s, v) => s + v, 0)] as const)
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, n).map(([k]) => k)
  const cells: DayNightCell[] = []
  for (const c of countries) {
    const row = sums.get(c) ?? []
    const hi = Math.max(0, ...Array.from({ length: 24 }, (_, h) => mean(row, h)).filter(Number.isFinite))
    for (let h = 0; h < 24; h++) {
      const m = mean(row, h)
      cells.push({ hour: h, country: c, mean: m, rel: Number.isFinite(m) && hi > 0 ? m / hi : Number.NaN })
    }
  }
  return { countries, names, cells, samples: points.length }
}

// TREND_CATEGORIES is the stacking order and, by position, the colour of each
// category in the trends chart. Adult is left out of the chart (it is only
// counted, in the treemap and the Torrents histograms).
export const TREND_CATEGORIES = ['video', 'audio', 'software', 'games', 'books', 'images', 'archives', 'other']

// categoryRows shapes hourly counts for a stacked area, dropping the hour
// still in progress (it would draw a false fall at the right edge).
export function categoryRows(hours: CategoryHour[], atSec: number): Row[] {
  const rows: Row[] = []
  for (const h of hours) {
    if (h.t + 3600 > atSec) continue
    const t = new Date(h.t * 1000)
    for (const c of TREND_CATEGORIES) rows.push({ t, v: h.counts[c] ?? 0, s: c })
  }
  return rows
}

export interface Rect { x: number; y: number; w: number; h: number }

// squarify lays items (sorted by value, descending, positive values only) out
// as a treemap in rect with the squarified algorithm (Bruls, Huizing and van
// Wijk): rows are grown while the worst aspect ratio keeps improving.
export function squarify<T extends { value: number }>(items: T[], rect: Rect): (T & Rect)[] {
  const list = items.filter(i => i.value > 0).sort((a, b) => b.value - a.value)
  const total = list.reduce((s, i) => s + i.value, 0)
  const out: (T & Rect)[] = []
  if (!list.length || total <= 0 || rect.w <= 0 || rect.h <= 0) return out
  const scale = (rect.w * rect.h) / total
  let { x, y, w, h } = rect
  let i = 0
  const worst = (areas: number[], side: number) => {
    const sum = areas.reduce((s, a) => s + a, 0)
    const mx = Math.max(...areas), mn = Math.min(...areas)
    return Math.max((side * side * mx) / (sum * sum), (sum * sum) / (side * side * mn))
  }
  while (i < list.length) {
    const side = Math.min(w, h)
    const row: number[] = []
    let j = i
    while (j < list.length) {
      const a = (list[j]?.value ?? 0) * scale
      if (row.length && worst([...row, a], side) > worst(row, side)) break
      row.push(a)
      j++
    }
    const sum = row.reduce((s, a) => s + a, 0)
    const thick = sum / side
    let off = 0
    row.forEach((a, k) => {
      const len = a / thick
      const it = list[i + k] as T
      out.push(w >= h ? { ...it, x, y: y + off, w: thick, h: len } : { ...it, x: x + off, y, w: len, h: thick })
      off += len
    })
    if (w >= h) { x += thick; w -= thick } else { y += thick; h -= thick }
    i = j
  }
  return out
}
