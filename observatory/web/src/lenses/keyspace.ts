import { SLICES } from './ring-math'

// Helpers for the Ring tools: turn a pasted infohash or magnet link into its
// place on the ring, and count the alive nodes around it. Pure functions; the
// data (alive nodes per slice) is what /api/keyspace already serves.

const B32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'

function fromBase32(s: string): string | undefined {
  let bits = 0, acc = 0
  let out = ''
  for (const ch of s.toUpperCase()) {
    const v = B32.indexOf(ch)
    if (v < 0) return undefined
    acc = (acc << 5) | v
    bits += 5
    if (bits >= 8) {
      bits -= 8
      out += ((acc >> bits) & 0xff).toString(16).padStart(2, '0')
      acc &= (1 << bits) - 1
    }
  }
  return out.length === 40 ? out : undefined
}

// parseKey reads what a visitor pasted: 40 hex characters, a 32-character
// base32 hash, urn:btih:<hash>, or a magnet link carrying one. It returns the
// lower-case hex infohash, or undefined when the text is none of those.
export function parseKey(input: string): string | undefined {
  let t = input.trim()
  const m = /^magnet:\?(.*)$/is.exec(t)
  if (m?.[1] !== undefined) {
    let xt: string | undefined
    try { xt = new URLSearchParams(m[1]).getAll('xt').find(x => /^urn:btih:/i.test(x)) } catch { return undefined }
    if (!xt) return undefined
    t = xt
  }
  t = t.replace(/^urn:btih:/i, '')
  if (/^[0-9a-f]{40}$/i.test(t)) return t.toLowerCase()
  if (/^[a-z2-7]{32}$/i.test(t)) return fromBase32(t)
  return undefined
}

// sliceOf is the ring slice of an infohash: its top 16 bits scaled to the 360
// slices, the same mapping the server uses.
export function sliceOf(hex: string): number {
  return Math.floor((Number.parseInt(hex.slice(0, 4), 16) * SLICES) / 65536)
}

export interface Neighbourhood { slice: number; here: number; near: number; total: number; radius: number; from: number; to: number }

// neighbourhood counts the alive nodes in a slice and within radius slices
// either side of it (the ring wraps), against all alive nodes.
export function neighbourhood(nodes: number[], slice: number, radius = 2): Neighbourhood {
  let near = 0
  for (let d = -radius; d <= radius; d++) near += nodes[(((slice + d) % SLICES) + SLICES) % SLICES] ?? 0
  return { slice, here: nodes[slice] ?? 0, near, total: nodes.reduce((s, n) => s + n, 0), radius,
    from: (((slice - radius) % SLICES) + SLICES) % SLICES, to: (slice + radius) % SLICES }
}

// describeKey is the sentence read out and shown for a lookup of a key.
export function describeKey(n: Neighbourhood, hex: string): string {
  const share = n.total ? ` (${((n.near / n.total) * 100).toFixed(2)}% of ${n.total.toLocaleString('en')} alive nodes)` : ''
  return `0x${hex.slice(0, 4)}… is in slice ${n.slice} of ${SLICES}. ${n.here.toLocaleString('en')} alive ${n.here === 1 ? 'node sits' : 'nodes sit'} in that slice and ${n.near.toLocaleString('en')} within ${n.radius} slices either side${share}.`
}

export interface XorBand { bits: number; from: number; to: number }

// xorBands returns nested keyspace intervals sharing 1..4 leading bits with hex,
// mapped onto the 360-slice ring for rendering concentric prefix arcs.
export function xorBands(hex: string): XorBand[] {
  const top16 = Number.parseInt(hex.slice(0, 4), 16)
  if (!Number.isFinite(top16)) return []
  const bands: XorBand[] = []
  for (let bits = 1; bits <= 4; bits++) {
    const span = 65536 >>> bits
    const base = (top16 & ~(span - 1)) >>> 0
    const from = Math.floor((base * SLICES) / 65536)
    const to = Math.max(from + 1, Math.ceil(((base + span) * SLICES) / 65536))
    bands.push({ bits, from, to })
  }
  return bands
}
