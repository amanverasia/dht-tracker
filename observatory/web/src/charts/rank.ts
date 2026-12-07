import type { Bucket } from '../types'

// This module stays free of DOM, Plot and country-code imports: the HUD
// uses it, so it ships in the first-load chunk.

// rankRows takes the first n buckets (already ranked by the server) and gives
// each its share of the total across all buckets.
export function rankRows(buckets: Bucket[] | undefined, n: number): { label: string; count: number; share: number }[] {
  const list = (buckets ?? []).slice(0, n)
  const total = (buckets ?? []).reduce((s, b) => s + b.count, 0) || 1
  return list.map(b => ({ label: b.label || b.key, count: b.count, share: b.count / total }))
}
