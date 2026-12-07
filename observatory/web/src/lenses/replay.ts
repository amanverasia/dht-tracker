import { SLICES } from './ring-math'
import type { LookupTrace } from '../types'

// Helpers for the lookup replay on the ring. A trace is a finished lookup
// reduced to ring slices: where it was heading and the slices it asked, in
// order. No node IDs or addresses are involved.

export const HOP_MS = 380

// circDist is the distance between two slices round the ring.
export function circDist(a: number, b: number): number {
  const d = Math.abs(a - b) % SLICES
  return Math.min(d, SLICES - d)
}

// hopsShown is how many hops of a replay have appeared after elapsed ms; a
// static replay (reduced motion) shows them all at once.
export function hopsShown(trace: LookupTrace, elapsedMs: number, still: boolean): number {
  return still ? trace.hops.length : Math.max(0, Math.min(trace.hops.length, Math.floor(elapsedMs / HOP_MS) + 1))
}

// replayDone is true once every hop has appeared and the arrival has pulsed.
export function replayDone(trace: LookupTrace, elapsedMs: number): boolean {
  return elapsedMs >= trace.hops.length * HOP_MS + 900
}

// summary describes a replayed lookup in words, for the page and for screen
// readers (which cannot follow the animation).
export function summary(trace: LookupTrace): string {
  const hops = trace.hops
  if (!hops.length) return `A lookup toward slice ${trace.target} (no queries recorded).`
  const answered = hops.filter(h => h.ok).length
  const closest = Math.min(...hops.map(h => circDist(h.slice, trace.target)))
  const first = circDist(hops[0]?.slice ?? 0, trace.target)
  return `A lookup toward slice ${trace.target} asked ${hops.length} ${hops.length === 1 ? 'node' : 'nodes'} (${answered} answered). It started ${first} slices from the target and its closest query landed ${closest} ${closest === 1 ? 'slice' : 'slices'} away. Queries by slice, in order: ${hops.map(h => h.slice).join(', ')}.`
}
