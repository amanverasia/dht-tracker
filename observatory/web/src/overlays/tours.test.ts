// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Store } from '../store'
import { show } from './tours'

afterEach(() => {
  document.body.replaceChildren()
  location.hash = ''
})

describe('guided tours dock', () => {
  it('mounts a floating non-blocking tour dock, navigates steps, shows live KPIs, and closes cleanly', () => {
    const store = new Store()
    store.apply({
      type: 'state',
      at: 1000,
      kpi: { nodesAlive: 4500, nodesSeen48h: 9000, torrentsInWindow: 12_000, bytesIndexed: 2e12, queriesPerSec: 88, responseRate: 0.72, funnel: { discovered: 10, fetched: 5, failed: 1 } },
      spark: { queries: [], discovered: [], responseRate: [] },
      ring: { slices: new Array(360).fill(1), chords: [], ticks: [] },
      graph: { nodes: [], edges: [] },
      feed: [],
    }, Date.now())

    const onClose = vi.fn()
    show('intro', { onClose, store })
    const dock = document.querySelector('.tour-dock')
    expect(dock).not.toBeNull()
    expect(document.querySelector('dialog')).toBeNull()
    expect(dock?.textContent).toContain('Step 1 / 5')
    expect(dock?.textContent).toContain('4.5k alive')
    expect(location.hash).toBe('#ring')

    const nextBtn = [...(dock?.querySelectorAll('button') ?? [])].find(b => b.textContent?.includes('Next'))
    nextBtn?.click()
    expect(dock?.textContent).toContain('Step 2 / 5')
    expect(location.hash).toBe('#stats/network')

    const closeBtn = dock?.querySelector<HTMLButtonElement>('button[aria-label="Close guided tour"]')
    closeBtn?.click()
    expect(document.querySelector('.tour-dock')).toBeNull()
    expect(onClose).toHaveBeenCalledOnce()
  })
})
