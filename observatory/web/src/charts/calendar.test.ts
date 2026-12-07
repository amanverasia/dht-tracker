// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import type { DailyRollup } from '../types'
import { archiveCalendar } from './calendar'

const rollup = (day: string, peak: number, torrents: number): DailyRollup => ({
  day,
  nodesAlivePeak: peak,
  nodesAliveAvg: Math.round(peak * 0.8),
  nodesSeenAvg: peak * 2,
  torrentsIndexed: torrents,
  bytesIndexed: torrents * 1_000_000,
  queriesPerSecAvg: 25,
  responseRateAvg: 0.72,
  bep51Pct: 68.4,
  bep42Pct: 79.1,
  topCountries: [{ key: 'DE', label: 'Germany', count: 120 }],
  topClients: [{ key: 'libtorrent', count: 300 }],
  topCategories: [{ key: 'software', count: 90 }],
})

describe('archiveCalendar', () => {
  it('renders a helpful empty message with no rollups', () => {
    const el = archiveCalendar([])
    expect(el.textContent).toContain('No daily macro archive days recorded yet')
  })

  it('renders day tiles and updates day comparison on click', () => {
    const el = archiveCalendar([
      rollup('2026-11-25', 1400, 3200),
      rollup('2026-11-24', 1000, 2800),
    ])
    const cells = el.querySelectorAll<HTMLButtonElement>('.archive-cal-cell')
    expect(cells).toHaveLength(2)
    // Sorted chronologically and defaults selection to newest day (2026-11-25) with delta vs 2026-11-24.
    const detail = el.querySelector('.archive-cal-detail')!
    expect(detail.textContent).toContain('2026-11-25')
    expect(detail.textContent).toContain('+400 vs 2026-11-24')

    cells[0]!.click()
    expect(detail.textContent).toContain('2026-11-24')
    expect(detail.textContent).toContain('Germany')
  })
})
