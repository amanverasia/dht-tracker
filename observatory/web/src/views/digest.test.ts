// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import type { Keyspace, Series, Snapshot } from '../types'
import { renderDispatch } from './digest'

const snap: Snapshot = {
  at: 1_700_086_400,
  countries: [{ key: 'DE', label: 'Germany', count: 400 }, { key: 'US', label: 'United States', count: 600 }],
  cities: [],
  asns: [],
  clients: [{ key: 'libtorrent', label: 'libtorrent', count: 500 }],
  hosting: [{ key: 'hosting', count: 350 }, { key: 'residential', count: 650 }],
  lifetime: [],
  latency: [],
  categories: [],
  extensions: [],
  sizes: [],
  fileCounts: [],
  swarms: [],
  words: [{ key: 'ubuntu', count: 25 }],
}

describe('renderDispatch', () => {
  it('summarizes alive nodes, delta vs 24h ago, country link, skew, and rising word', () => {
    const earlier: Snapshot = {
      ...snap,
      at: 1_700_000_000,
      countries: [{ key: 'DE', label: 'Germany', count: 300 }, { key: 'US', label: 'United States', count: 500 }],
    }
    const series: Series[] = [
      { metric: 'nodes_alive', points: [{ t: 1_700_086_300, v: 1000 }] },
      { metric: 'bep51_pct', points: [{ t: 1_700_086_300, v: 42.5 }] },
    ]
    const keyspace: Keyspace = { at: 1_700_086_400, nodes: [], skewScore: 18 }

    const el = renderDispatch({ snap, earlier, series, keyspace })
    const text = el.textContent ?? ''
    expect(text).toContain('DISPATCH')
    expect(text).toContain('1.0k alive DHT nodes')
    expect(text).toContain('+25.0% vs 24h ago')
    expect(text).toContain('led by Germany')
    expect(text).toContain('top client libtorrent')
    expect(text).toContain('35% hosting')
    expect(text).toContain('42.5% BEP 51')
    expect(text).toContain('keyspace skew 18/100')
    expect(text).toContain('rising term “ubuntu”')
    expect(el.querySelector('a[href="#country=DE"]')?.textContent).toBe('Germany')
    expect(el.querySelector('a[href="#stats/protocol"]')).not.toBeNull()
  })

  it('handles sparse snapshots without earlier data cleanly', () => {
    const emptySnap: Snapshot = {
      at: 0,
      countries: [],
      cities: [],
      asns: [],
      clients: [],
      hosting: [],
      lifetime: [],
      latency: [],
      categories: [],
      extensions: [],
      sizes: [],
      fileCounts: [],
      swarms: [],
      words: [],
    }
    const el = renderDispatch({ snap: emptySnap })
    const text = el.textContent ?? ''
    expect(text).toContain('0 alive DHT nodes')
    expect(text).not.toContain('vs 24h ago')
  })
})
