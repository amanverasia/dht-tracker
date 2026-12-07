import { h } from '../dom'
import { count, pct } from '../format'
import { countryLink } from '../links'
import type { Keyspace, Series, Snapshot } from '../types'

function sumBuckets(bs: { key: string; count: number }[] | undefined): number {
  return (bs ?? []).reduce((s, b) => s + b.count, 0)
}

function pctDiffText(now: number, prev: number): string {
  if (prev <= 0) return ''
  const d = ((now - prev) / prev) * 100
  const sign = d >= 0 ? '+' : ''
  return ` (${sign}${d.toFixed(1)}% vs 24h ago)`
}

export function renderDispatch(opts: {
  snap: Snapshot
  earlier?: Snapshot
  series?: Series[]
  keyspace?: Keyspace
}): HTMLElement {
  const { snap, earlier, series, keyspace } = opts
  const aliveSeries = series?.find(s => s.metric === 'nodes_alive')?.points.at(-1)?.v
  const aliveTotal = Math.round(aliveSeries ?? sumBuckets(snap.countries))
  const prevTotal = earlier ? sumBuckets(earlier.countries) : 0

  const topCountry = (snap.countries ?? []).find(c => c.key !== 'other' && c.key !== '??')
  const topClient = (snap.clients ?? []).find(c => c.key !== 'other' && c.key !== 'unknown')
  const hosting = (snap.hosting ?? []).find(b => b.key === 'hosting')?.count ?? 0
  const hostingTotal = sumBuckets(snap.hosting)
  const bep51 = series?.find(s => s.metric === 'bep51_pct')?.points.at(-1)?.v
  const topWord = (snap.words ?? [])[0]

  const parts: (Node | string)[] = []
  parts.push(
    h('strong', {}, count(aliveTotal)),
    ` alive DHT nodes${prevTotal > 0 ? pctDiffText(aliveTotal, prevTotal) : ''}`,
  )
  if (topCountry) {
    parts.push(' · led by ', countryLink(topCountry.key, topCountry.label || topCountry.key))
    if (aliveTotal > 0) parts.push(` (${pct(topCountry.count / aliveTotal)})`)
  }
  if (topClient) {
    parts.push(` · top client ${topClient.label || topClient.key}`)
  }
  if (hostingTotal > 0) {
    parts.push(` · ${pct(hosting / hostingTotal)} hosting`)
  }
  if (bep51 !== undefined) {
    parts.push(` · ${bep51.toFixed(1)}% BEP 51`)
  }
  if (keyspace?.skewScore !== undefined) {
    parts.push(` · keyspace skew ${keyspace.skewScore}/100`)
  }
  if (topWord) {
    parts.push(` · rising term “${topWord.key}”`)
  }
  parts.push(' · ', h('a', { href: '#stats/protocol', class: 'entity-link' }, 'protocol details →'))

  return h('p', { class: 'dispatch', role: 'region', 'aria-label': 'Network editorial dispatch' },
    h('span', { class: 'label' }, 'DISPATCH '),
    ...parts,
  )
}
