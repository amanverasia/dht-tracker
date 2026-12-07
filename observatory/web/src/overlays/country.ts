import { getCountries, getHistory } from '../api'
import { rankRows } from '../charts/rank'
import { h } from '../dom'
import { ago, count, pct } from '../format'
import { helpLink } from '../help'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import type { Bucket, CountryInfo, HistoryPoint } from '../types'

function countryDisplayName(code: string, fallback?: string): string {
  if (fallback) return fallback
  try {
    const dn = new Intl.DisplayNames(['en'], { type: 'region' })
    return dn.of(code.toUpperCase()) ?? code.toUpperCase()
  } catch {
    return code.toUpperCase()
  }
}

function breakdown(title: string, buckets: Bucket[], total: number, kind?: 'as'): HTMLElement {
  const rows = rankRows(buckets, 8)
  if (!rows.length) {
    return h('section', {}, h('h3', {}, title), h('p', { class: 'label' }, 'too few nodes to list without singling any out'))
  }
  return h('section', {}, h('h3', {}, title), h('div', { class: 'rank' }, ...rows.flatMap(r => {
    const lbl = kind === 'as'
      ? h('a', { href: `#as=${encodeURIComponent(r.label.split(' ')[0] || r.label)}`, class: 'entity-link' }, r.label)
      : h('span', {}, r.label)
    return [
      lbl,
      h('span', { class: 'num' }, `${count(r.count)} · ${pct(r.count / Math.max(1, total))}`),
      h('div', { class: 'bar' }, h('span', { style: `width:${(r.share * 100).toFixed(1)}%` })),
    ]
  })))
}

function hourlyRhythm(code: string, points: HistoryPoint[]): HTMLElement | null {
  if (!points.length) return null
  const sums = Array.from({ length: 24 }, () => 0)
  const counts = Array.from({ length: 24 }, () => 0)
  for (const pt of points) {
    const hr = new Date(pt.at * 1000).getUTCHours()
    const match = pt.countries.find(c => c.key.toUpperCase() === code)
    sums[hr] = (sums[hr] ?? 0) + (match?.count ?? 0)
    counts[hr] = (counts[hr] ?? 0) + 1
  }
  const avgs = sums.map((sum, hr) => {
    const cnt = counts[hr] ?? 0
    return cnt > 0 ? sum / cnt : 0
  })
  const peak = Math.max(...avgs)
  if (peak <= 0) return null
  return h('section', {},
    h('h3', {}, '24h UTC activity rhythm'),
    h('div', { class: 'utc-rhythm', role: 'img', 'aria-label': `Average alive nodes by UTC hour for ${code}` },
      ...avgs.map((v, hr) => h('div', { class: 'utc-bar-col', title: `${String(hr).padStart(2, '0')}:00 UTC · ${Math.round(v)} avg nodes` },
        h('span', { class: 'utc-bar', style: `height:${Math.max(4, Math.round((v / peak) * 100))}%` }),
        hr % 6 === 0 ? h('span', { class: 'label' }, String(hr).padStart(2, '0')) : null,
      )),
    ),
  )
}

export function findCountry(countries: CountryInfo[], code: string): CountryInfo | undefined {
  const want = code.trim().toUpperCase()
  return countries.find(c => c.key.toUpperCase() === want)
}

export function show(code: string, hooks: { onClose: () => void }) {
  const iso = code.trim().toUpperCase()
  const panel = openPanel({
    id: 'country',
    title: countryDisplayName(iso),
    isOwn: hash => {
      const o = parseHash(hash).overlay
      return o?.kind === 'country' && o.code === iso
    },
    onClose: hooks.onClose,
  })
  panel.body.replaceChildren(h('p', { role: 'status' }, 'Loading…'))
  panel.dialog.setAttribute('aria-busy', 'true')

  Promise.all([getCountries(), getHistory().catch(() => ({ points: [] }))]).then(([res, hist]) => {
    if (!panel.dialog.isConnected) return
    const c = findCountry(res.countries, iso)
    if (!c) {
      panel.body.replaceChildren(
        h('p', {}, `No details for “${iso}”. Countries need at least five alive nodes to appear here.`),
        h('p', {}, h('a', { href: '#stats' }, 'Back to Stats')),
      )
      return
    }
    const name = countryDisplayName(iso, c.label)
    panel.setTitle(`${name} (${c.key})`)
    const total = Math.max(1, res.total)
    const hostingPct = pct(c.hosting / Math.max(1, c.count))
    const residentialPct = pct(c.residential / Math.max(1, c.count))

    const asnBuckets: Bucket[] = c.asns.map(b => ({
      key: b.key,
      label: b.label ? `${b.key} ${b.label}` : b.key,
      count: b.count,
    }))

    const rhythm = hourlyRhythm(iso, hist.points)
    panel.body.replaceChildren(
      h('p', { class: 'label' }, `${c.key} · alive nodes in the last 15 minutes · snapshot ${res.at ? ago(res.at) : 'pending'}`),
      h('p', {},
        h('b', { class: 'num' }, count(c.count)), ` alive nodes (${pct(c.count / total)} of known network) · `,
        h('b', { class: 'num' }, `${hostingPct}`), ' hosting · ',
        h('b', { class: 'num' }, `${residentialPct}`), ' residential.'),
      h('p', { class: 'label' },
        `Protocol flags: BEP 51 indexing ${c.bep51Pct.toFixed(1)}% · BEP 42 IP-compliant IDs ${c.bep42Pct.toFixed(1)}%`),
      ...(rhythm ? [rhythm] : []),
      breakdown('Top networks (ASNs)', asnBuckets, c.count, 'as'),
      breakdown('Client software', c.clients, c.count),
      breakdown('Cities', c.cities, c.count),
      h('p', { class: 'label' }, 'Counts of alive nodes only; rows with fewer than five nodes are omitted. ', helpLink('countries', 'country explorer')),
      h('p', {}, h('a', { href: '#stats' }, 'All countries in Stats'), ' · ', h('a', { href: '#stats/protocol' }, 'BEP compliance in Protocol'), ' · ', h('a', { href: `#compare=${c.key},${c.key === 'US' ? 'DE' : 'US'}` }, `Compare ${c.key} with…`)),
    )
  }).catch(() => {
    if (panel.dialog.isConnected) panel.body.replaceChildren(h('p', {}, 'Could not load country details. Try again in a moment.'))
  }).finally(() => panel.dialog.removeAttribute('aria-busy'))
}
