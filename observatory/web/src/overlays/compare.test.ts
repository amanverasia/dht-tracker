// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ASNs, Countries, History } from '../types'
import { dualCircadianSVG, show } from './compare'

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  location.hash = ''
})

const countries: Countries = {
  at: 1_800_000_000,
  total: 1000,
  countries: [
    { key: 'DE', label: 'Germany', count: 400, hosting: 300, residential: 100, bep51Pct: 72, bep42Pct: 84, asns: [{ key: 'AS24940', label: 'Hetzner', count: 200 }], clients: [{ key: 'libtorrent', count: 300 }], cities: [] },
    { key: 'JP', label: 'Japan', count: 250, hosting: 50, residential: 200, bep51Pct: 60, bep42Pct: 91, asns: [{ key: 'AS4713', label: 'OCN', count: 120 }], clients: [{ key: 'uTorrent', count: 150 }], cities: [] },
  ],
}

const asns: ASNs = {
  at: 1_800_000_000,
  total: 600,
  asns: [
    { key: 'AS24940', org: 'Hetzner Online GmbH', count: 250, hosting: true, countries: [{ key: 'DE', label: 'Germany', count: 200 }], clients: [{ key: 'libtorrent', count: 200 }] },
    { key: 'AS4713', org: 'NTT OCN', count: 120, hosting: false, countries: [{ key: 'JP', label: 'Japan', count: 120 }], clients: [{ key: 'uTorrent', count: 80 }] },
  ],
}

const history: History = {
  points: [
    { at: Date.UTC(2026, 10, 26, 6, 0, 0) / 1000, countries: [{ key: 'DE', count: 350 }, { key: 'JP', count: 260 }], clients: [] },
    { at: Date.UTC(2026, 10, 26, 18, 0, 0) / 1000, countries: [{ key: 'DE', count: 420 }, { key: 'JP', count: 210 }], clients: [] },
  ],
}

describe('compare overlay', () => {
  it('renders side-by-side country cards and dual circadian SVG overlay', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('/countries')) return new Response(JSON.stringify(countries), { status: 200 })
      if (url.includes('/asns')) return new Response(JSON.stringify(asns), { status: 200 })
      return new Response(JSON.stringify(history), { status: 200 })
    }))
    location.hash = '#compare=DE,JP'
    show('DE', 'JP', { onClose: () => {} })

    const dlg = document.querySelector('dialog.compare-dialog')
    expect(dlg).not.toBeNull()
    await vi.waitFor(() => expect(dlg?.textContent).toContain('Germany (DE)'))
    expect(dlg?.textContent).toContain('Japan (JP)')
    expect(dlg?.textContent).toContain('BEP 51 72.0%')
    expect(dlg?.querySelector('svg.compare-svg')).not.toBeNull()

    const swap = [...(dlg?.querySelectorAll('button') ?? [])].find(b => b.textContent?.includes('Swap'))
    swap?.click()
    expect(location.hash).toBe('#compare=JP,DE')
  })

  it('switches into ASN compare mode and computes dualCircadianSVG safely', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('/countries')) return new Response(JSON.stringify(countries), { status: 200 })
      if (url.includes('/asns')) return new Response(JSON.stringify(asns), { status: 200 })
      return new Response(JSON.stringify(history), { status: 200 })
    }))
    location.hash = '#compare=AS24940,AS4713'
    show('AS24940', 'AS4713', { onClose: () => {} })
    const dlg = document.querySelector('dialog.compare-dialog')
    await vi.waitFor(() => expect(dlg?.textContent).toContain('Hetzner Online GmbH'))
    expect(dlg?.textContent).toContain('NTT OCN')

    expect(dualCircadianSVG('DE', 'Germany', 'JP', 'Japan', [])).toBeNull()
  })
})
