import { API_TIMEOUT_MS } from './config'
import type {
  Archive, ASNs, Countries, Ecosystem, History, Insights, Keyspace, Leaderboards,
  Lookups, NodeStatus, Referrals, SearchFilters, Series, Snapshot, SnapshotTimes, Torrent, WireLog,
} from './types'

// ApiError is an HTTP error answer, carrying its status, so callers can tell
// "not found" from an outage. Network failures reject with a plain error.
// retryAfter is the Retry-After header in seconds, when the server sent one.
export class ApiError extends Error {
  constructor(public status: number, url: string, public retryAfter?: number) { super(`${url}: ${status}`) }
}

function retryAfterOf(r: Response): number | undefined {
  const n = Number(r.headers?.get('Retry-After'))
  return Number.isFinite(n) && n > 0 ? n : undefined
}

// request runs fetch with a timeout and an optional caller signal, so a stuck
// connection or a stale load can be cut off.
async function request(url: string, init: RequestInit, signal?: AbortSignal): Promise<Response> {
  const ctrl = new AbortController()
  const abort = () => ctrl.abort()
  const timer = setTimeout(abort, API_TIMEOUT_MS)
  if (signal?.aborted) abort()
  else signal?.addEventListener('abort', abort, { once: true })
  try {
    return await fetch(url, { ...init, signal: ctrl.signal })
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener('abort', abort)
  }
}

async function get<T>(url: string, signal?: AbortSignal): Promise<T> {
  const r = await request(url, {}, signal)
  if (!r.ok) throw new ApiError(r.status, url, retryAfterOf(r))
  return (await r.json()) as T
}

// getDistributions fetches the latest snapshot, or the one stored at exactly
// `at` (a time from getSnapshotTimes, so the server never has to redirect).
export const getDistributions = (signal?: AbortSignal, at?: number) =>
  get<Snapshot>(at ? `/api/distributions?at=${Math.floor(at)}` : '/api/distributions', signal)
export const getSnapshotTimes = (signal?: AbortSignal) => get<SnapshotTimes>('/api/snapshots', signal)
export const getHistory = (signal?: AbortSignal) => get<History>('/api/history', signal)
export const getASNs = (signal?: AbortSignal) => get<ASNs>('/api/asns', signal)
export const getCountries = (signal?: AbortSignal) => get<Countries>('/api/countries', signal)
export const getEcosystem = (signal?: AbortSignal) => get<Ecosystem>('/api/ecosystem', signal)
export const getReferrals = (signal?: AbortSignal) => get<Referrals>('/api/referrals', signal)
export const getArchive = (days: 30 | 90 | 365 = 30, signal?: AbortSignal) => get<Archive>(`/api/archive?days=${days}`, signal)
export const getKeyspace = (signal?: AbortSignal) => get<Keyspace>('/api/keyspace', signal)
export const getLookups = (signal?: AbortSignal) => get<Lookups>('/api/lookups', signal)
export const getInsights = (signal?: AbortSignal) => get<Insights>('/api/insights', signal)
export const getBoards = (window: string, signal?: AbortSignal) => get<Leaderboards>(`/api/leaderboards?window=${encodeURIComponent(window)}`, signal)
export const getNodeStatus = (signal?: AbortSignal) => get<NodeStatus>('/api/node', signal)
export const getWire = (method = '', limit = 50, signal?: AbortSignal) =>
  get<WireLog>(`/api/wire?limit=${limit}` + (method ? `&method=${encodeURIComponent(method)}` : ''), signal)
export const getSeries = (metrics: string[], range = '48h', signal?: AbortSignal) =>
  get<Series[]>(`/api/series/batch?range=${range}&` + metrics.map(m => 'metric=' + encodeURIComponent(m)).join('&'), signal)
export const getTop = (limit = 20, signal?: AbortSignal) => get<Torrent[]>(`/api/torrents/top?limit=${limit}`, signal)
export const getRecent = (limit = 50, category = '', signal?: AbortSignal) =>
  get<Torrent[]>(`/api/torrents/recent?limit=${limit}` + (category ? `&category=${encodeURIComponent(category)}` : ''), signal)
export const getTorrent = (ih: string, signal?: AbortSignal) => get<Torrent>(`/api/torrent/${encodeURIComponent(ih)}`, signal)
export const search = (q: string, categoryOrOpts: string | SearchFilters = '', signal?: AbortSignal, limit?: number) => {
  const opts: SearchFilters = typeof categoryOrOpts === 'string' ? { category: categoryOrOpts } : categoryOrOpts
  const parts: string[] = []
  if (q) parts.push(`q=${encodeURIComponent(q)}`)
  if (opts.category) parts.push(`category=${encodeURIComponent(opts.category)}`)
  if (opts.ext) parts.push(`ext=${encodeURIComponent(opts.ext)}`)
  if (opts.minSize && opts.minSize > 0) parts.push(`min_size=${Math.floor(opts.minSize)}`)
  if (opts.maxSize && opts.maxSize > 0) parts.push(`max_size=${Math.floor(opts.maxSize)}`)
  if (opts.scraped) parts.push('scraped=1')
  if (limit) parts.push(`limit=${limit}`)
  return get<Torrent[]>(`/api/search?${parts.join('&')}`, signal)
}

// reportTorrent asks the operator to review a torrent. Only the infohash and
// a fixed reason code are sent.
export type ReportReason = 'abuse' | 'adult' | 'other'
export async function reportTorrent(ih: string, reason: ReportReason): Promise<void> {
  const url = `/api/report?infohash=${encodeURIComponent(ih)}&reason=${reason}`
  const r = await request(url, { method: 'POST' })
  if (!r.ok) throw new Error(`${url}: ${r.status}`)
}
