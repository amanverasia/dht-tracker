import { h } from '../dom'
import { bytes, count } from '../format'
import type { DailyRollup } from '../types'

// archiveCalendar renders a GitHub-style daily heatmap over stored macro rollups.
// Selecting any day reveals its exact totals and compares them against the previous recorded day.
export function archiveCalendar(rollups: DailyRollup[]): HTMLElement {
  const wrap = h('div', { class: 'archive-cal-wrap' })
  if (!rollups.length) {
    wrap.append(h('p', { class: 'label' }, 'No daily macro archive days recorded yet.'))
    return wrap
  }

  const sorted = [...rollups].sort((a, b) => a.day.localeCompare(b.day))
  const peakMax = Math.max(1, ...sorted.map(r => r.nodesAlivePeak))
  const detail = h('div', { class: 'archive-cal-detail', role: 'status' })
  const grid = h('div', { class: 'archive-cal-grid', role: 'listbox', 'aria-label': 'Daily archive calendar' })

  const cells: HTMLButtonElement[] = []
  const selectDay = (idx: number) => {
    const cur = sorted[idx]
    if (!cur) return
    cells.forEach((c, i) => {
      c.setAttribute('aria-selected', String(i === idx))
      c.classList.toggle('active', i === idx)
    })
    const prev = idx > 0 ? sorted[idx - 1] : undefined
    const deltaText = (now: number, before: number | undefined, fmt: (n: number) => string) => {
      if (before === undefined) return ''
      const diff = now - before
      if (diff === 0) return ' (±0)'
      return ` (${diff > 0 ? '+' : '−'}${fmt(Math.abs(diff))} vs ${prev?.day})`
    }
    const topC = cur.topCountries?.[0]
    const topCat = cur.topCategories?.[0]
    detail.replaceChildren(
      h('strong', {}, cur.day),
      h('span', { class: 'label' },
        ` Peak alive: ${count(cur.nodesAlivePeak)}${deltaText(cur.nodesAlivePeak, prev?.nodesAlivePeak, count)}`
        + ` · Avg alive: ${count(cur.nodesAliveAvg)}`
        + ` · Torrents: ${count(cur.torrentsIndexed)}${deltaText(cur.torrentsIndexed, prev?.torrentsIndexed, count)}`
        + ` · ${bytes(cur.bytesIndexed)}`
        + ` · BEP51 ${cur.bep51Pct.toFixed(1)}% / BEP42 ${cur.bep42Pct.toFixed(1)}%`
        + (topC ? ` · Top country: ${topC.label || topC.key}` : '')
        + (topCat ? ` · Top category: ${topCat.key}` : ''),
      ),
    )
  }

  sorted.forEach((r, idx) => {
    const ratio = r.nodesAlivePeak / peakMax
    const level = ratio <= 0 ? 0 : ratio < 0.25 ? 1 : ratio < 0.5 ? 2 : ratio < 0.75 ? 3 : 4
    const btn = h('button', {
      type: 'button',
      class: `archive-cal-cell level-${level}`,
      role: 'option',
      'aria-selected': 'false',
      'aria-label': `${r.day}: peak ${count(r.nodesAlivePeak)} alive nodes, ${count(r.torrentsIndexed)} torrents`,
      title: `${r.day} — peak ${count(r.nodesAlivePeak)} alive, ${count(r.torrentsIndexed)} torrents`,
    }, r.day.slice(5))
    btn.addEventListener('click', () => selectDay(idx))
    cells.push(btn)
    grid.append(btn)
  })

  selectDay(sorted.length - 1)
  wrap.append(grid, detail)
  return wrap
}
