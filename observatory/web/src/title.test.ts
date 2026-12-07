import { describe, expect, it } from 'vitest'
import { HOME_TITLE, overlayTitle, titleFor } from './title'

describe('titleFor', () => {
  it('names each view', () => {
    expect(titleFor('ring')).toBe(HOME_TITLE)
    expect(titleFor('graph')).toBe('Graph · Estudely DHT Tracker')
    expect(titleFor('stats')).toBe('Network · Stats · Estudely DHT Tracker')
    expect(titleFor('stats', { section: 'crawler' })).toBe('Crawler · Stats · Estudely DHT Tracker')
  })
  it('puts a search in the title', () => {
    expect(titleFor('stats', { query: 'ubuntu' })).toContain('Search: “ubuntu”')
  })
})

describe('new views', () => {
  it('names the new Stats tabs, the keyspace lookup and overlays', () => {
    expect(titleFor('stats', { section: 'protocol' })).toBe('Protocol · Stats · Estudely DHT Tracker')
    expect(titleFor('stats', { section: 'trends' })).toBe('Trends · Stats · Estudely DHT Tracker')
    expect(titleFor('stats', { section: 'boards' })).toBe('Leaderboards · Stats · Estudely DHT Tracker')
    expect(titleFor('ring', { key: 'ab'.repeat(20) })).toContain('Keyspace lookup')
    expect(overlayTitle({ kind: 'node' })).toContain('About this node')
    expect(overlayTitle({ kind: 'api' })).toContain('API & Feeds')
    expect(overlayTitle({ kind: 'learn' })).toContain('Learn')
    expect(overlayTitle({ kind: 'country', code: 'de' })).toBe('Country DE · Estudely DHT Tracker')
    expect(overlayTitle({ kind: 'as', id: 'AS1136' })).toBe('Network AS1136 · Estudely DHT Tracker')
  })
})
