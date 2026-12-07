// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { show } from './almanac'

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  location.hash = ''
})

describe('DHT Broadsheet almanac overlay', () => {
  it('typesets the broadsheet and omits masked and adult swarms strictly', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.includes('/distributions')) {
        return new Response(JSON.stringify({
          at: 1_800_000_000,
          countries: [{ key: 'DE', label: 'Germany', count: 500 }],
          asns: [{ key: 'AS24940', label: 'Hetzner', count: 300 }],
          clients: [{ key: 'libtorrent', count: 400 }],
        }), { status: 200 })
      }
      if (url.includes('/countries')) {
        return new Response(JSON.stringify({ at: 1_800_000_000, total: 1000, countries: [{ key: 'DE', label: 'Germany', count: 500, hosting: 300, residential: 200, bep51Pct: 70, bep42Pct: 80, asns: [], clients: [], cities: [] }] }), { status: 200 })
      }
      if (url.includes('/ecosystem')) {
        return new Response(JSON.stringify({ at: 1_800_000_000, total: 1000, bep42Pct: 81.2, bep51Pct: 69.5, clients: [], exoticClients: [], compliance: [], hostingLifetimes: { hosting: [], residential: [], unknown: [] }, prefixLatency: [] }), { status: 200 })
      }
      if (url.includes('/keyspace')) {
        return new Response(JSON.stringify({ at: 1_800_000_000, nodes: new Array(360).fill(5), skewScore: 14, cv: 0.14, weather: 'Elevated density near slice 180.' }), { status: 200 })
      }
      if (url.includes('/leaderboards')) {
        return new Response(JSON.stringify({
          window: '24h',
          swarms: [
            { infohash: 'a'.repeat(40), name: 'Ubuntu 26.04 ISO', size: 4e9, files: 1, category: 'software', seeders: 200, leechers: 20, firstSeen: 1, lastSeen: 2 },
            { infohash: 'b'.repeat(40), name: 'Secret Adult Title', size: 1e9, files: 1, category: 'adult', seeders: 999, leechers: 99, firstSeen: 1, lastSeen: 2 },
            { infohash: 'c'.repeat(40), name: 'Masked Title', size: 1e9, files: 1, category: 'video', seeders: 500, leechers: 10, firstSeen: 1, lastSeen: 2, masked: true },
          ],
          large: [],
          complaints: [],
        }), { status: 200 })
      }
      return new Response(JSON.stringify({
        days: 30,
        rollups: [{ day: '2026-11-25', nodesAlivePeak: 1500, nodesAliveAvg: 1200, nodesSeenAvg: 3000, torrentsIndexed: 4200, bytesIndexed: 8e12, queriesPerSecAvg: 30, responseRateAvg: 0.75, bep51Pct: 69, bep42Pct: 81, topCountries: [], topClients: [], topCategories: [] }],
      }), { status: 200 })
    }))

    location.hash = '#almanac'
    show({ onClose: () => {} })
    const sheet = document.querySelector('.broadsheet')
    await vi.waitFor(() => expect(document.querySelector('.broadsheet')?.textContent).toContain('Ubuntu 26.04 ISO'))
    const text = (sheet ?? document.querySelector('dialog.almanac-dialog'))?.textContent ?? ''
    expect(text).toContain('The Mainline DHT Broadsheet')
    expect(text).toContain('Elevated density near slice 180')
    expect(text).toContain('2026-11-25')
    expect(text).not.toContain('Secret Adult Title')
    expect(text).not.toContain('Masked Title')
  })

  it('handles null arrays from a fresh empty server without throwing', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({
      at: 0, total: 0, countries: null, asns: null, clients: null, swarms: null, rollups: null, nodes: [],
    }), { status: 200 })))
    location.hash = '#almanac'
    show({ onClose: () => {} })
    await vi.waitFor(() => expect(document.querySelector('.broadsheet')?.textContent).toContain('Mainline DHT Broadsheet'))
  })
})
