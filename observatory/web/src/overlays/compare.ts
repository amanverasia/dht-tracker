import { getASNs, getCountries, getHistory } from '../api'
import { rankRows } from '../charts/rank'
import { h } from '../dom'
import { count, pct } from '../format'
import { overlayHash, parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import { overlayTitle } from '../title'
import type { ASInfo, Bucket, CountryInfo, HistoryPoint } from '../types'

type Mode = 'country' | 'as'
const NS = 'http://www.w3.org/2000/svg'

const sEl = (tag: string, attrs: Record<string, string> = {}, text?: string) => {
  const el = document.createElementNS(NS, tag)
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v)
  if (text !== undefined) el.textContent = text
  return el
}

function hourCurve(code: string, points: HistoryPoint[]): number[] {
  const sums = Array.from({ length: 24 }, () => 0)
  const counts = Array.from({ length: 24 }, () => 0)
  for (const pt of points) {
    const hr = new Date(pt.at * 1000).getUTCHours()
    const match = pt.countries.find(c => c.key.toUpperCase() === code.toUpperCase())
    sums[hr] = (sums[hr] ?? 0) + (match?.count ?? 0)
    counts[hr] = (counts[hr] ?? 0) + 1
  }
  return sums.map((s, i) => {
    const n = counts[i] ?? 0
    return n > 0 ? s / n : 0
  })
}

export function dualCircadianSVG(codeA: string, labelA: string, codeB: string, labelB: string, points: HistoryPoint[]): HTMLElement | null {
  if (!points.length) return null
  const aVals = hourCurve(codeA, points)
  const bVals = hourCurve(codeB, points)
  const peak = Math.max(...aVals, ...bVals)
  if (peak <= 0) return null

  const W = 540
  const H = 132
  const padL = 24
  const padR = 10
  const padT = 14
  const padB = 22
  const pw = W - padL - padR
  const ph = H - padT - padB
  const toPts = (vals: number[]) => vals.map((v, i) => {
    const x = padL + (i / 23) * pw
    const y = padT + ph - (v / peak) * ph
    return `${x.toFixed(1)},${y.toFixed(1)}`
  }).join(' ')

  const svg = sEl('svg', { viewBox: `0 0 ${W} ${H}`, class: 'compare-svg', role: 'img', 'aria-label': `24h UTC activity comparison between ${labelA} and ${labelB}` })
  svg.append(
    sEl('line', { x1: String(padL), y1: String(padT + ph), x2: String(W - padR), y2: String(padT + ph), stroke: 'var(--hair)' }),
    sEl('polyline', { fill: 'none', stroke: 'var(--blue)', 'stroke-width': '2', points: toPts(aVals) }),
    sEl('polyline', { fill: 'none', stroke: 'var(--rust)', 'stroke-width': '2', points: toPts(bVals) }),
  )
  for (const hr of [0, 6, 12, 18, 23]) {
    const x = padL + (hr / 23) * pw
    svg.append(sEl('text', { x: x.toFixed(1), y: String(H - 6), 'text-anchor': 'middle', class: 'label' }, `${String(hr).padStart(2, '0')}h`))
  }

  return h('section', { class: 'compare-chart-wrap' },
    h('h3', {}, '24h UTC circadian overlay'),
    h('div', { class: 'compare-legend label' },
      h('span', { style: 'color: var(--blue)' }, `■ ${labelA}`),
      h('span', { style: 'color: var(--rust)' }, `■ ${labelB}`),
    ),
    svg as unknown as Element,
  )
}

function miniRank(title: string, buckets: Bucket[], total: number): HTMLElement {
  const rows = rankRows(buckets, 5)
  if (!rows.length) return h('div', {}, h('h4', {}, title), h('p', { class: 'label' }, 'Too few nodes (<5)'))
  return h('div', {}, h('h4', {}, title), h('div', { class: 'rank' }, ...rows.flatMap(r => [
    h('span', {}, r.label),
    h('span', { class: 'num' }, `${count(r.count)} · ${pct(r.count / Math.max(1, total))}`),
    h('div', { class: 'bar' }, h('span', { style: `width:${(r.share * 100).toFixed(1)}%` })),
  ])))
}

export function show(initialA: string, initialB: string, hooks: { onClose: () => void }) {
  const origin = location.origin && location.origin !== 'null' ? location.origin : 'https://dht-tracker.esdy.cc'
  let aId = initialA.trim() || 'DE'
  let bId = initialB.trim() || 'US'
  let mode: Mode = /^as\d+$/i.test(aId) || /^as\d+$/i.test(bId) ? 'as' : 'country'

  const panel = openPanel({
    id: 'compare',
    title: 'Head-to-Head Compare',
    isOwn: hash => parseHash(hash).overlay?.kind === 'compare',
    onClose: hooks.onClose,
  })
  panel.dialog.classList.add('compare-dialog')
  panel.body.replaceChildren(h('p', { role: 'status' }, 'Loading comparison data…'))

  Promise.all([
    getCountries().catch(() => ({ at: 0, total: 0, countries: [] as CountryInfo[] })),
    getASNs().catch(() => ({ at: 0, total: 0, asns: [] as ASInfo[] })),
    getHistory().catch(() => ({ points: [] as HistoryPoint[] })),
  ]).then(([countriesRes, asnsRes, histRes]) => {
    if (!panel.dialog.isConnected) return
    const countries = countriesRes.countries ?? []
    const asns = asnsRes.asns ?? []
    const histPoints = histRes.points ?? []

    const syncUrl = () => {
      const next = overlayHash({ kind: 'compare', a: aId, b: bId })
      if (location.hash !== next) history.replaceState(null, '', next)
      document.title = overlayTitle({ kind: 'compare', a: aId, b: bId })
      panel.setTitle(`Compare ${aId} vs ${bId}`)
    }

    const render = () => {
      if (!panel.dialog.isConnected) return
      const items = mode === 'country'
        ? countries.map(c => ({ id: c.key, label: `${c.key} · ${c.label || c.key} (${count(c.count)})` }))
        : asns.map(a => ({ id: a.key, label: `${a.key} · ${a.org || a.key} (${count(a.count)})` }))

      if (items.length && !items.some(x => x.id.toUpperCase() === aId.toUpperCase())) aId = items[0]?.id ?? aId
      if (items.length && !items.some(x => x.id.toUpperCase() === bId.toUpperCase())) bId = items[1]?.id ?? items[0]?.id ?? bId
      syncUrl()

      const makeSel = (val: string, label: string, onPick: (next: string) => void) => {
        const sel = h('select', { 'aria-label': label },
          ...items.map(it => h('option', { value: it.id, selected: it.id.toUpperCase() === val.toUpperCase() }, it.label)),
        ) as HTMLSelectElement
        sel.addEventListener('change', () => { onPick(sel.value); render() })
        return sel
      }

      const modeCountries = h('button', { type: 'button', class: 'seg-btn', 'aria-pressed': String(mode === 'country') }, 'Countries')
      const modeASNs = h('button', { type: 'button', class: 'seg-btn', 'aria-pressed': String(mode === 'as') }, 'Networks (ASNs)')
      modeCountries.addEventListener('click', () => {
        if (mode === 'country') return
        mode = 'country'
        aId = countries[0]?.key ?? 'DE'
        bId = countries[1]?.key ?? 'US'
        render()
      })
      modeASNs.addEventListener('click', () => {
        if (mode === 'as') return
        mode = 'as'
        aId = asns[0]?.key ?? 'AS24940'
        bId = asns[1]?.key ?? 'AS16509'
        render()
      })

      const swapBtn = h('button', { type: 'button', class: 'btn-inline', title: 'Swap sides' }, '⇄ Swap')
      swapBtn.addEventListener('click', () => { const tmp = aId; aId = bId; bId = tmp; render() })

      const curlBtn = h('button', { type: 'button', class: 'btn-inline' }, 'Copy curl')
      curlBtn.addEventListener('click', () => {
        const cmd = `curl -s "${origin}/compare/${encodeURIComponent(aId)}/${encodeURIComponent(bId)}"`
        void navigator.clipboard?.writeText(cmd).then(() => {
          curlBtn.textContent = 'Copied'
          setTimeout(() => { if (curlBtn.isConnected) curlBtn.textContent = 'Copy curl' }, 1400)
        }).catch(() => { /* ignore */ })
      })

      let cards: HTMLElement
      let chart: HTMLElement | null = null
      if (mode === 'country') {
        const ca = countries.find(c => c.key.toUpperCase() === aId.toUpperCase())
        const cb = countries.find(c => c.key.toUpperCase() === bId.toUpperCase())
        const total = Math.max(1, countriesRes.total)
        const card = (c: CountryInfo | undefined, fallbackCode: string, accentVar: string) => {
          if (!c) return h('section', { class: 'compare-card' }, h('h3', {}, fallbackCode), h('p', { class: 'label' }, 'Needs at least 5 alive nodes to compare.'))
          const hPct = pct(c.hosting / Math.max(1, c.count))
          const rPct = pct(c.residential / Math.max(1, c.count))
          return h('section', { class: 'compare-card' },
            h('h3', { style: `border-bottom: 2px solid var(${accentVar}); padding-bottom: 4px;` },
              h('a', { href: `#country=${c.key}`, class: 'entity-link' }, `${c.label || c.key} (${c.key})`),
            ),
            h('p', {}, h('b', { class: 'num' }, count(c.count)), ` alive (${pct(c.count / total)})`),
            h('p', { class: 'label' }, `${hPct} hosting · ${rPct} residential`),
            h('p', { class: 'label' }, `BEP 51 ${c.bep51Pct.toFixed(1)}% · BEP 42 ${c.bep42Pct.toFixed(1)}%`),
            miniRank('Top clients', c.clients ?? [], c.count),
            miniRank('Top ASNs', (c.asns ?? []).map(x => ({ key: x.key, label: x.label ? `${x.key} ${x.label}` : x.key, count: x.count })), c.count),
          )
        }
        cards = h('div', { class: 'compare-grid' }, card(ca, aId, '--blue'), card(cb, bId, '--rust'))
        if (ca && cb) chart = dualCircadianSVG(ca.key, ca.label || ca.key, cb.key, cb.label || cb.key, histPoints)
      } else {
        const aa = asns.find(x => x.key.toUpperCase() === aId.toUpperCase())
        const ab = asns.find(x => x.key.toUpperCase() === bId.toUpperCase())
        const total = Math.max(1, asnsRes.total)
        const card = (a: ASInfo | undefined, fallbackId: string, accentVar: string) => {
          if (!a) return h('section', { class: 'compare-card' }, h('h3', {}, fallbackId), h('p', { class: 'label' }, 'Not in top 50 active ASNs right now.'))
          return h('section', { class: 'compare-card' },
            h('h3', { style: `border-bottom: 2px solid var(${accentVar}); padding-bottom: 4px;` },
              h('a', { href: `#as=${encodeURIComponent(a.key)}`, class: 'entity-link' }, `${a.key} · ${a.org}`),
            ),
            h('p', {}, h('b', { class: 'num' }, count(a.count)), ` alive (${pct(a.count / total)})`),
            h('p', { class: 'label' }, a.hosting ? 'Hosting / cloud network' : 'Residential / ISP network'),
            miniRank('Countries', a.countries ?? [], a.count),
            miniRank('Clients', a.clients ?? [], a.count),
          )
        }
        cards = h('div', { class: 'compare-grid' }, card(aa, aId, '--blue'), card(ab, bId, '--rust'))
      }

      panel.body.replaceChildren(
        h('div', { class: 'compare-controls' },
          h('div', { class: 'seg-grid' }, modeCountries, modeASNs),
          h('div', { class: 'compare-pickers' },
            makeSel(aId, 'Side A', v => { aId = v }),
            swapBtn,
            makeSel(bId, 'Side B', v => { bId = v }),
            curlBtn,
          ),
        ),
        cards,
        ...(chart ? [chart] : []),
      )
    }

    render()
  })
}
