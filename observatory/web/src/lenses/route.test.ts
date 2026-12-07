import { describe, expect, it } from 'vitest'
import { graphHash, isAboutHash, lensFromHash, overlayHash, parseHash, ringHash, statsHash, torrentHash } from './route'

describe('lensFromHash', () => {
  it('maps the URL hash to a view', () => {
    expect(lensFromHash('#ring')).toBe('ring')
    expect(lensFromHash('#graph')).toBe('graph')
    expect(lensFromHash('#stats')).toBe('stats')
    expect(lensFromHash('#STATS')).toBe('stats')
  })
  it('ignores anything else', () => {
    expect(lensFromHash('')).toBeUndefined()
    expect(lensFromHash('#')).toBeUndefined()
    expect(lensFromHash('#nope')).toBeUndefined()
    expect(lensFromHash('#<img src=x>')).toBeUndefined()
  })
})

describe('isAboutHash', () => {
  it('recognises the about overlay link', () => {
    expect(isAboutHash('#about')).toBe(true)
    expect(isAboutHash('#ABOUT')).toBe(true)
    expect(isAboutHash('#stats')).toBe(false)
    expect(isAboutHash('')).toBe(false)
  })
})

describe('stats, search and torrent links (#24)', () => {
  const ih = 'ab'.repeat(20)
  it('reads Stats tab and range', () => {
    expect(parseHash('#stats')).toEqual({ lens: 'stats' })
    expect(parseHash('#stats/torrents')).toEqual({ lens: 'stats', section: 'torrents' })
    expect(parseHash('#stats/crawler&range=6h')).toEqual({ lens: 'stats', section: 'crawler', range: '6h' })
    expect(parseHash('#stats&range=1h')).toEqual({ lens: 'stats', range: '1h' })
    expect(lensFromHash('#stats/network')).toBe('stats')
  })
  it('drops unknown tabs and ranges', () => {
    expect(parseHash('#stats/nope&range=7y')).toEqual({ lens: 'stats' })
    expect(parseHash('#stats/search')).toEqual({ lens: 'stats' })
  })
  it('reads and writes a search category, ignoring unknown ones', () => {
    expect(parseHash('#search=ubuntu&cat=software')).toEqual({ lens: 'stats', query: 'ubuntu', category: 'software' })
    expect(parseHash('#search=ubuntu&cat=bogus')).toEqual({ lens: 'stats', query: 'ubuntu' })
    expect(parseHash('#search=a%26cat%3Dvideo')).toEqual({ lens: 'stats', query: 'a&cat=video' })
    expect(statsHash({ query: 'a b', category: 'video' })).toBe('#search=a%20b&cat=video')
    expect(statsHash({ query: 'a b' })).toBe('#search=a%20b')
  })
  it('reads a search, decoding the query', () => {
    expect(parseHash('#search=ubuntu%2024.04')).toEqual({ lens: 'stats', query: 'ubuntu 24.04' })
    expect(parseHash('#search=a%26b')).toEqual({ lens: 'stats', query: 'a&b' })
    expect(lensFromHash('#search=x')).toBe('stats')
    expect(parseHash('#search=')).toEqual({ lens: 'stats' })
    expect(parseHash('#search=%E0%A4%A')).toEqual({ lens: 'stats' }) // malformed escape
    expect(parseHash('#search=' + 'x'.repeat(300)).query!.length).toBe(200)
  })
  it('reads a torrent link only for a well-formed infohash', () => {
    expect(parseHash('#t=' + ih)).toEqual({ torrent: ih })
    expect(parseHash('#t=' + ih.toUpperCase())).toEqual({ torrent: ih })
    expect(parseHash('#t=xyz')).toEqual({})
    expect(parseHash('#t=' + ih + '0')).toEqual({})
    expect(lensFromHash('#t=' + ih)).toBeUndefined()
  })
  it('writes links that read back the same', () => {
    expect(statsHash({})).toBe('#stats')
    expect(statsHash({ section: 'network', range: '48h' })).toBe('#stats')
    expect(statsHash({ section: 'torrents', range: '6h' })).toBe('#stats/torrents&range=6h')
    expect(statsHash({ section: 'crawler', range: '6h', query: 'a&b c' })).toBe('#search=a%26b%20c')
    expect(parseHash(statsHash({ query: 'a&b c' }))).toEqual({ lens: 'stats', query: 'a&b c' })
    expect(torrentHash(ih)).toBe('#t=' + ih)
  })
})

describe('timelapse, ring key and overlay links', () => {
  const ih = 'ab'.repeat(20)
  it('reads the new Stats tabs and a snapshot time', () => {
    expect(parseHash('#stats/trends')).toEqual({ lens: 'stats', section: 'trends' })
    expect(parseHash('#stats/boards&range=6h')).toEqual({ lens: 'stats', section: 'boards', range: '6h' })
    expect(parseHash('#stats/network&at=1800000000')).toEqual({ lens: 'stats', section: 'network', at: 1800000000 })
    expect(parseHash('#stats&at=abc')).toEqual({ lens: 'stats' })
    expect(parseHash('#stats&at=12')).toEqual({ lens: 'stats' })
    expect(statsHash({ section: 'torrents', at: 1800000000 })).toBe('#stats/torrents&at=1800000000')
    expect(statsHash({ section: 'trends' })).toBe('#stats/trends')
  })
  it('reads an infohash for the ring, dropping a malformed one', () => {
    expect(parseHash(`#ring&key=${ih}`)).toEqual({ lens: 'ring', key: ih })
    expect(parseHash(`#ring&key=${ih.toUpperCase()}`)).toEqual({ lens: 'ring', key: ih })
    expect(parseHash('#ring&key=zz')).toEqual({ lens: 'ring' })
    expect(ringHash(ih)).toBe(`#ring&key=${ih}`)
    expect(ringHash()).toBe('#ring')
  })
  it('reads overlay links', () => {
    expect(parseHash('#node')).toEqual({ overlay: { kind: 'node' } })
    expect(parseHash('#learn')).toEqual({ overlay: { kind: 'learn' } })
    expect(parseHash('#learn/bep-51')).toEqual({ overlay: { kind: 'learn', topic: 'bep-51' } })
    expect(parseHash('#learn/<script>')).toEqual({})
    expect(parseHash('#as=AS1136')).toEqual({ overlay: { kind: 'as', id: 'AS1136' } })
    expect(parseHash('#as=Hetzner%20Online%20GmbH')).toEqual({ overlay: { kind: 'as', id: 'Hetzner Online GmbH' } })
    expect(parseHash('#as=')).toEqual({})
    expect(parseHash('#as=%E0%A4%A')).toEqual({})
    expect(parseHash(`#as=${'x'.repeat(500)}`).overlay).toEqual({ kind: 'as', id: 'x'.repeat(80) })
  })
  it('writes overlay links that read back', () => {
    for (const o of [{ kind: 'node' }, { kind: 'api' }, { kind: 'learn' }, { kind: 'learn', topic: 'ring' }, { kind: 'country', code: 'DE' }, { kind: 'as', id: 'A&B Net' }] as const) {
      expect(parseHash(overlayHash(o))).toEqual({ overlay: o })
    }
  })
  it('parses protocol tab, country/api overlays, kiosk flags, and search filters', () => {
    expect(parseHash('#stats/protocol')).toEqual({ lens: 'stats', section: 'protocol' })
    expect(parseHash('#country=de')).toEqual({ overlay: { kind: 'country', code: 'DE' } })
    expect(parseHash('#country=usa')).toEqual({})
    expect(parseHash('#api')).toEqual({ overlay: { kind: 'api' } })
    expect(parseHash('#ring&kiosk=1')).toEqual({ lens: 'ring', kiosk: true })
    expect(parseHash('#graph&kiosk=1')).toEqual({ lens: 'graph', kiosk: true })
    expect(ringHash(undefined, true)).toBe('#ring&kiosk=1')
    expect(graphHash(true)).toBe('#graph&kiosk=1')
    const f = parseHash('#search=ubuntu&cat=software&ext=.mkv&min=1000&max=9000&scraped=1')
    expect(f).toEqual({ lens: 'stats', query: 'ubuntu', category: 'software', ext: 'mkv', minSize: 1000, maxSize: 9000, scraped: true })
    expect(parseHash(statsHash(f))).toEqual(f)
    expect(parseHash('#search=&ext=flac')).toEqual({ lens: 'stats', ext: 'flac' })
  })
  it('reads observatory v3 overlay routes cleanly', () => {
    for (const o of [
      { kind: 'settings' },
      { kind: 'settings', tab: 'sound' },
      { kind: 'terminal' },
      { kind: 'terminal', cmd: 'map' },
      { kind: 'wire' },
      { kind: 'almanac' },
      { kind: 'compare', a: 'DE', b: 'JP' },
      { kind: 'compare', a: 'AS24940', b: 'AS16509' },
      { kind: 'tour' },
      { kind: 'tour', id: 'protocol' },
    ] as const) {
      expect(parseHash(overlayHash(o))).toEqual({ overlay: o })
    }
    expect(parseHash('#compare')).toEqual({ overlay: { kind: 'compare', a: 'DE', b: 'US' } })
    expect(parseHash('#compare=jp')).toEqual({ overlay: { kind: 'compare', a: 'JP', b: 'US' } })
    expect(parseHash('#terminal/country%20DE')).toEqual({ overlay: { kind: 'terminal', cmd: 'country DE' } })
  })
})
