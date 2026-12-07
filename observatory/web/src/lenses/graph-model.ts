import type { GraphNode } from '../types'

export type RGBA = [number, number, number, number]

export function hexToRGBA(hex: string, a = 1): RGBA {
  const v = hex.replace('#', '')
  return [parseInt(v.slice(0, 2), 16) / 255, parseInt(v.slice(2, 4), 16) / 255, parseInt(v.slice(4, 6), 16) / 255, a]
}

// palette gives the most frequent keys (one per css colour) their own colour;
// everything else shares otherColor and is summed into an "other" legend row.
export function palette(nodes: GraphNode[], mode: 'client' | 'country' | 'hosting', cssColors: string[], otherColor: string) {
  const keyOf = (x: GraphNode) =>
    mode === 'client'
      ? (x.client || 'unknown')
      : mode === 'country'
        ? (x.country || '??')
        : (x.asOrg ? (x.hosting ? 'hosting / cloud' : 'residential / ISP') : 'unknown')
  const counts = new Map<string, number>()
  for (const x of nodes) counts.set(keyOf(x), (counts.get(keyOf(x)) ?? 0) + 1)
  const ranked = [...counts.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  const top = ranked.slice(0, cssColors.length)
  const colorByKey = new Map(top.map(([k], i) => [k, hexToRGBA(cssColors[i] ?? otherColor)]))
  const other = hexToRGBA(otherColor)
  const legend = top.map(([key, count], i) => ({ key, color: cssColors[i] ?? otherColor, count }))
  const rest = ranked.slice(cssColors.length).reduce((s, [, c]) => s + c, 0)
  if (rest > 0) legend.push({ key: 'other', color: otherColor, count: rest })
  return { colorOf: (x: GraphNode): RGBA => colorByKey.get(keyOf(x)) ?? other, legend }
}

// buildArrays lays the store's nodes and edges out as cosmos.gl arrays. Known
// ids keep their previous position; new ids start near a linked node that has
// one, or at a random spot in the middle of the space. Dangling edges are dropped.
// SPACE_SIZE is the cosmos.gl simulation space. Its gravity pulls every point
// toward (SPACE_SIZE/2, SPACE_SIZE/2), so new nodes must spawn around that
// centre too, or the whole cloud drifts across the view as gravity re-centres it.
export const SPACE_SIZE = 4096

export function buildArrays(nodes: GraphNode[], edges: [string, string][], prev: Map<string, [number, number]>, colorOf: (n: GraphNode) => RGBA, spread = SPACE_SIZE) {
  const ids = nodes.map(x => x.id)
  const index = new Map(ids.map((id, i) => [id, i]))
  const positions = new Float32Array(ids.length * 2)
  const colors = new Float32Array(ids.length * 4)
  const neighbour = new Map<string, string>()
  const links: number[] = []
  for (const [a, b] of edges) {
    const ia = index.get(a), ib = index.get(b)
    if (ia === undefined || ib === undefined) continue
    links.push(ia, ib)
    if (!neighbour.has(b)) neighbour.set(b, a)
    if (!neighbour.has(a)) neighbour.set(a, b)
  }
  nodes.forEach((x, i) => {
    let p = prev.get(x.id)
    if (!p || !Number.isFinite(p[0]) || !Number.isFinite(p[1])) {
      const nb = neighbour.get(x.id)
      const q = nb ? prev.get(nb) : undefined
      p = q && Number.isFinite(q[0]) && Number.isFinite(q[1])
        ? [q[0] + (Math.random() - 0.5) * 40, q[1] + (Math.random() - 0.5) * 40]
        : [spread / 2 + (Math.random() - 0.5) * spread * 0.5, spread / 2 + (Math.random() - 0.5) * spread * 0.5]
    }
    positions[i * 2] = p[0]
    positions[i * 2 + 1] = p[1]
    colors.set(colorOf(x), i * 4)
  })
  return { ids, positions, links: new Float32Array(links), colors }
}
