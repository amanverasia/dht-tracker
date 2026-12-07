// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Store } from '../store'
import { mountSeismograph } from './seismograph'

afterEach(() => { document.body.replaceChildren() })

describe('mountSeismograph', () => {
  it('mounts 4-channel readout, pauses/resumes, and tears down cleanly', () => {
    const store = new Store()
    store.apply({
      type: 'state',
      at: 1000,
      kpi: { nodesAlive: 2000, nodesSeen48h: 5000, torrentsInWindow: 8000, bytesIndexed: 1e12, queriesPerSec: 42, responseRate: 0.78, funnel: { discovered: 100, fetched: 60, failed: 12 } },
      spark: { queries: [{ t: 990, v: 40 }, { t: 1000, v: 42 }], discovered: [{ t: 990, v: 2.1 }, { t: 1000, v: 3.4 }], responseRate: [{ t: 990, v: 0.75 }, { t: 1000, v: 0.78 }] },
      ring: { slices: new Array(360).fill(1), chords: [], ticks: [] },
      graph: { nodes: [], edges: [] },
      feed: [],
    }, Date.now())

    const host = document.createElement('div')
    document.body.append(host)
    const onClose = vi.fn()
    const handle = mountSeismograph(host, store, { onClose })

    const readout = host.querySelector('.seismo-readout')?.textContent ?? ''
    expect(readout).toContain('42 q/s')
    expect(readout).toContain('3.4 disc/s')

    const pauseBtn = [...host.querySelectorAll('button')].find(b => b.textContent === 'Pause')!
    pauseBtn.click()
    expect(pauseBtn.textContent).toBe('Resume')
    pauseBtn.click()
    expect(pauseBtn.textContent).toBe('Pause')

    const closeBtn = host.querySelector<HTMLButtonElement>('button[aria-label="Close seismograph"]')!
    closeBtn.click()
    expect(onClose).toHaveBeenCalledOnce()

    handle.destroy()
    expect(host.querySelector('.seismograph')).toBeNull()
  })
})
