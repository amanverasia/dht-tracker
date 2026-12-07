// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ASNs, Countries, History, NodeStatus } from '../types'
import { findNetwork, show as showAS } from './as'
import { show as showAPI } from './api'
import { show as showCountry } from './country'
import { BEP_TITLES, content, PROTOCOL, VIEWS, show as showLearn } from './learn'
import { openOverlay } from './open'
import { render, show as showNode } from './node'

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); document.body.replaceChildren(); location.hash = '' })

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })

const asns: ASNs = { at: 1_800_000_000, total: 100, asns: [
  { key: 'AS24940', org: 'Hetzner Online GmbH', count: 40, hosting: true, countries: [{ key: 'DE', label: 'Germany', count: 30 }, { key: 'FI', label: 'Finland', count: 10 }], clients: [{ key: 'libtorrent', count: 25 }, { key: 'uTorrent', count: 15 }] },
  { key: 'AS1136', org: '<img src=x onerror=alert(1)>', count: 12, hosting: false, countries: [], clients: [] },
] }

describe('network owner panel', () => {
  it('finds a network by AS number or by organisation name, ignoring case', () => {
    expect(findNetwork(asns.asns, 'as24940')?.key).toBe('AS24940')
    expect(findNetwork(asns.asns, ' hetzner online gmbh ')?.key).toBe('AS24940')
    expect(findNetwork(asns.asns, 'nope')).toBeUndefined()
  })
  it('shows counts, the hosting flag, countries and clients as text', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(asns)))
    location.hash = '#as=AS24940'
    const onClose = vi.fn()
    showAS('AS24940', { onClose })
    const dlg = document.querySelector('dialog')!
    await vi.waitFor(() => expect(dlg.textContent).toContain('Hetzner Online GmbH'))
    expect(dlg.querySelector('h2')!.textContent).toBe('Hetzner Online GmbH')
    expect(dlg.textContent).toContain('40 alive nodes, 40% of those with a known network')
    expect(dlg.textContent).toContain('A hosting or cloud network')
    expect(dlg.textContent).toContain('Germany')
    expect(dlg.textContent).toContain('libtorrent')
    expect(dlg.textContent).toContain('fewer than five nodes')
    expect(dlg.getAttribute('aria-busy')).toBeNull()
    // Closing runs the callback once; Back/forward away from #as= closes it too.
    location.hash = '#stats'
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    expect(document.querySelector('dialog')).toBeNull()
    expect(onClose).toHaveBeenCalledOnce()
  })
  it('renders a hostile organisation name as text and explains a network that is not listed', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(asns)))
    showAS('AS1136', { onClose: () => {} })
    const dlg = document.querySelector('dialog')!
    await vi.waitFor(() => expect(dlg.querySelector('h2')!.textContent).toContain('<img'))
    expect(dlg.querySelector('img')).toBeNull()
    expect(dlg.textContent).toContain('too few nodes to list')
    expect(dlg.textContent).toContain('home and office connections')
    showAS('AS999999', { onClose: () => {} })
    await vi.waitFor(() => expect(document.querySelector('dialog')!.textContent).toContain('No details for “AS999999”'))
  })
  it('says so when the data cannot load', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({}, 503)))
    showAS('AS1', { onClose: () => {} })
    await vi.waitFor(() => expect(document.querySelector('dialog')!.textContent).toContain('Could not load network details'))
  })
})

const status: NodeStatus = {
  at: 1, version: 'abc123def456', uptimeSeconds: 90_000,
  config: { packetsPerSecond: 1000, inboundPerSecond: 5000, inboundPerSourcePerSecond: 5, queriesPerSourcePerMinute: 10, fetchConcurrency: 800, crawlWorkers: 256 },
  table: { size: 19, bucketCapacity: 8, buckets: [{ prefix: 0, count: 8 }, { prefix: 1, count: 8 }, { prefix: 2, count: 3 }] },
  rates: { packetsOutPerSecond: 640, packetsInPerSecond: 900, queriesPerSecond: 500, responseRate: 0.41 },
  dropped: { windowMinutes: 10, inboundLimited: 120, inboundLimitedPerSource: 100, inboundLimitedGlobal: 20, malformedReplies: 4, metadataDialsRefused: 9 },
  queues: { frontier: 12_000, fetchQueue: 30, fetchWaitP50Seconds: 2.5, gated: 1, sightings: 77, goroutines: 900 },
}

describe('About this node', () => {
  it('lays out the caps next to what happened, with real meters', () => {
    const box = document.createElement('div')
    box.append(...render(status))
    const text = box.textContent!
    expect(text).toContain('build abc123def456')
    expect(text).toContain('up 1d 1h')
    expect(text).toContain('640 of 1.0k allowed')
    expect(text).toContain('at most 10 per address per minute')
    expect(text).toContain('Routing table: 19 nodes')
    const meters = [...box.querySelectorAll('meter')]
    expect(meters.length).toBe(2 + 3)
    expect(meters[0]!.getAttribute('value')).toBe('640')
    expect(meters[0]!.getAttribute('max')).toBe('1000')
    expect(meters.every(m => m.getAttribute('aria-label'))).toBe(true)
    expect(box.querySelector('a[href="#learn/politeness"]')).not.toBeNull()
    // Nothing identifying the node.
    expect(text).not.toMatch(/[0-9a-f]{40}|\b\d{1,3}(\.\d{1,3}){3}\b/)
  })
  it('loads, refreshes while open, and stops when closed', async () => {
    vi.useFakeTimers()
    const fetchFn = vi.fn(async () => json(status))
    vi.stubGlobal('fetch', fetchFn)
    location.hash = '#node'
    showNode(undefined, { onClose: () => {} })
    await vi.advanceTimersByTimeAsync(0)
    expect(document.querySelector('dialog')!.textContent).toContain('Routing table')
    await vi.advanceTimersByTimeAsync(15_000)
    expect(fetchFn).toHaveBeenCalledTimes(2)
    document.querySelector<HTMLButtonElement>('dialog .close')!.click()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchFn).toHaveBeenCalledTimes(2)
  })
  it('keeps what it showed when a refresh fails', async () => {
    vi.useFakeTimers()
    let up = true
    vi.stubGlobal('fetch', vi.fn(async () => (up ? json(status) : json({}, 503))))
    location.hash = '#node'
    showNode(undefined, { onClose: () => {} })
    await vi.advanceTimersByTimeAsync(0)
    up = false
    await vi.advanceTimersByTimeAsync(15_000)
    expect(document.querySelector('dialog')!.textContent).toContain('Routing table')
  })
})

describe('glossary', () => {
  it('explains every view and the BEPs, linking each spec', () => {
    const box = document.createElement('div')
    box.append(...content())
    const hrefs = [...box.querySelectorAll<HTMLAnchorElement>('a[target=_blank]')].map(a => a.getAttribute('href'))
    for (const n of Object.keys(BEP_TITLES)) expect(hrefs).toContain(`https://www.bittorrent.org/beps/bep_${n.padStart(4, '0')}.html`)
    for (const n of [5, 9, 10, 33, 42, 51]) expect(BEP_TITLES[n]).toBeTruthy()
    for (const e of [...VIEWS, ...PROTOCOL]) expect(box.querySelector(`#learn-${e.id}`), e.id).not.toBeNull()
    expect(new Set([...VIEWS, ...PROTOCOL].map(e => e.id)).size).toBe(VIEWS.length + PROTOCOL.length)
    for (const a of box.querySelectorAll<HTMLAnchorElement>('a[target=_blank]')) expect(a.rel).toContain('noopener')
  })
  it('has an entry behind every "?" link the app makes', () => {
    const ids = new Set([...VIEWS, ...PROTOCOL].map(e => e.id))
    for (const topic of ['map', 'networks', 'clients', 'treemap', 'lifecycle', 'trends', 'daynight', 'boards', 'bep-51', 'bep-9', 'bep-33', 'timelapse', 'keyspace', 'politeness', 'ring', 'lookup', 'feeds']) {
      expect(ids.has(topic), topic).toBe(true)
    }
  })
  it('opens at a topic, scrolled to and focused', () => {
    location.hash = '#learn/bep-33'
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    showLearn('bep-33', { onClose: () => {} })
    const target = document.querySelector<HTMLElement>('#learn-bep-33')!
    expect(scrolled).toHaveBeenCalled()
    expect(document.activeElement).toBe(target)
    expect(target.classList.contains('learn-target')).toBe(true)
  })
  it('ignores a topic that does not exist', () => {
    location.hash = '#learn/zzz'
    showLearn('zzz', { onClose: () => {} })
    expect(document.querySelector('.learn-target')).toBeNull()
  })
})

describe('openOverlay', () => {
  it('opens one overlay at a time, replacing the last', async () => {
    vi.stubGlobal('fetch', vi.fn(async (u: string) => json(String(u).includes('node') ? status : asns)))
    await openOverlay({ kind: 'learn' }, { onClose: () => {} })
    expect(document.querySelectorAll('dialog').length).toBe(1)
    await openOverlay({ kind: 'as', id: 'AS24940' }, { onClose: () => {} })
    expect(document.querySelectorAll('dialog').length).toBe(1)
    expect(document.querySelector('dialog h2')!.id).toBe('as-title')
    await openOverlay({ kind: 'node' }, { onClose: () => {} })
    expect(document.querySelector('dialog h2')!.id).toBe('node-title')
    await openOverlay({ kind: 'api' }, { onClose: () => {} })
    expect(document.querySelector('dialog h2')!.id).toBe('api-title')
  })
})

describe('Country Explorer and API Explorer', () => {
  const co: Countries = {
    at: 1_800_000_000, total: 100, countries: [{
      key: 'DE', label: 'Germany', count: 40, hosting: 30, residential: 10, bep51Pct: 80, bep42Pct: 65,
      asns: [{ key: 'AS24940', label: 'Hetzner Online GmbH', count: 28 }],
      clients: [{ key: 'libtorrent', count: 25 }],
      cities: [{ key: 'Falkenstein|DE', label: 'Falkenstein', count: 12 }],
    }],
  }
  const hist: History = { points: [{ at: 1_800_000_000, countries: [{ key: 'DE', count: 40 }], clients: [] }] }

  it('shows Country Explorer metrics and deep ASN link without XSS', async () => {
    vi.stubGlobal('fetch', vi.fn(async (u: string) => json(String(u).includes('history') ? hist : co)))
    location.hash = '#country=DE'
    showCountry('de', { onClose: () => {} })
    const dlg = document.querySelector('dialog')!
    await vi.waitFor(() => expect(dlg.textContent).toContain('Germany (DE)'))
    expect(dlg.textContent).toContain('BEP 51 indexing 80.0%')
    expect(dlg.querySelector('a[href="#as=AS24940"]')).not.toBeNull()
  })

  it('shows API Explorer endpoints and updates badge preview metric', () => {
    location.hash = '#api'
    showAPI({ onClose: () => {} })
    const dlg = document.querySelector('dialog')!
    expect(dlg.textContent).toContain('/api/countries')
    const sel = dlg.querySelector('select')!
    sel.value = 'qps'
    sel.dispatchEvent(new Event('change'))
    expect(dlg.querySelector('img')!.getAttribute('src')).toBe('/badge.svg?metric=qps')
  })
})
