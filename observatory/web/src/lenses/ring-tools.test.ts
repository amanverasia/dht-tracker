// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { getSettings, initSettings } from '../settings'
import type { Torrent } from '../types'
import { type Api, mountRingTools } from './ring-tools'

afterEach(() => {
  document.body.replaceChildren()
  localStorage.clear()
  initSettings()
})

const ih = '80'.padEnd(40, 'a')
const nodes = new Array<number>(360).fill(1)
const trace = { at: 1, target: 100, hops: [{ slice: 10, ok: true }, { slice: 99, ok: true }] }
const torrent = (over: Partial<Torrent> = {}): Torrent => ({ infohash: ih, name: 'Some Linux ISO', size: 1, files: 1, category: 'software', seeders: 0, leechers: 0, firstSeen: 1, lastSeen: 2, ...over })

function setup(over: Partial<Api> = {}, reduced = false) {
  const api: Api = {
    keyspace: vi.fn(async () => ({ at: 1, nodes })),
    lookups: vi.fn(async () => [trace]),
    torrent: vi.fn(async () => torrent()),
    ...over,
  }
  const onKey = vi.fn(), onSave = vi.fn()
  const root = document.createElement('div')
  document.body.append(root)
  const tools = mountRingTools(root, { api, reduced: () => reduced, onKey, onSave, now: () => 5000 })
  const input = root.querySelector<HTMLInputElement>('input')!
  const submit = () => root.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
  const outs = () => [...root.querySelectorAll('.ring-out')].map(o => o.textContent)
  return { api, onKey, onSave, root, tools, input, submit, outs, button: (text: string) => [...root.querySelectorAll('button')].find(b => b.textContent?.includes(text))! }
}

describe('ring tools: placing an infohash', () => {
  it('puts a pasted magnet link on its slice and reports the neighbourhood and whether we hold it', async () => {
    const { tools, input, submit, onKey, outs, api } = setup()
    input.value = `magnet:?xt=urn:btih:${ih.toUpperCase()}&dn=x`
    submit()
    expect(onKey).toHaveBeenCalledWith(ih)
    expect(tools.highlight()).toEqual({ key: ih, slice: 180, radius: 2 })
    await vi.waitFor(() => expect(outs()[0]).toContain('We have this torrent: “Some Linux ISO”.'))
    expect(outs()[0]).toContain('is in slice 180 of 360')
    expect(outs()[0]).toContain('5 within 2 slices')
    expect(api.torrent).toHaveBeenCalledWith(ih)
    // It only reads what the site already has: nothing is looked up on the DHT.
    expect(api.keyspace).toHaveBeenCalledTimes(1)
  })
  it('keeps a masked title hidden, and says when we do not hold the torrent', async () => {
    const a = setup({ torrent: async () => torrent({ masked: true, name: 'Adult content' }) })
    a.input.value = ih
    a.submit()
    await vi.waitFor(() => expect(a.outs()[0]).toContain('its title is hidden'))
    expect(a.outs()[0]).not.toContain('Adult content')
    const b = setup({ torrent: async () => null })
    b.input.value = ih
    b.submit()
    await vi.waitFor(() => expect(b.outs()[0]).toContain('do not have this torrent'))
  })
  it('degrades when the lookups fail', async () => {
    const a = setup({ keyspace: async () => { throw new Error('x') }, torrent: async () => { throw new Error('x') } })
    a.input.value = ih
    a.submit()
    await vi.waitFor(() => expect(a.outs()[0]).toContain('node counts are unavailable'))
    expect(a.outs()[0]).toContain('Could not check whether we have this torrent')
  })
  it('explains a value that is not an infohash, and clears', () => {
    const { tools, input, submit, onKey, outs, button } = setup()
    input.value = 'ubuntu'
    submit()
    expect(outs()[0]).toContain('not an infohash')
    expect(tools.highlight()).toBeUndefined()
    expect(onKey).not.toHaveBeenCalled()
    tools.setKey(ih, { quiet: true })
    expect(onKey).not.toHaveBeenCalled()
    expect(tools.key()).toBe(ih)
    button('clear').click()
    expect(tools.highlight()).toBeUndefined()
    expect(onKey).toHaveBeenLastCalledWith(undefined)
    expect(input.value).toBe('')
  })
  it('lets a slow answer for an old key lose to a newer one', async () => {
    let release: (n: { at: number; nodes: number[] }) => void = () => {}
    const slow = new Promise<{ at: number; nodes: number[] }>(r => { release = r })
    let calls = 0
    const { tools, outs } = setup({ keyspace: () => (calls++ === 0 ? slow : Promise.resolve({ at: 1, nodes })) })
    tools.setKey('00'.padEnd(40, '0'))
    tools.setKey(ih)
    await vi.waitFor(() => expect(outs()[0]).toContain('slice 180'))
    release({ at: 1, nodes: new Array<number>(360).fill(7) })
    await new Promise(r => setTimeout(r, 10))
    expect(outs()[0]).toContain('slice 180')
    expect(outs()[0]).not.toContain('slice 0 ')
  })
})

describe('ring tools: lookup replay and save', () => {
  it('replays the newest lookup in words, cycling through the ones kept', async () => {
    const { tools, button, outs, api } = setup({ lookups: vi.fn(async () => [trace, { ...trace, target: 5 }]) })
    expect(tools.replay()).toBeUndefined()
    button('replay').click()
    await vi.waitFor(() => expect(tools.replay()).toBeDefined())
    expect(tools.replay()).toEqual({ trace, start: 5000 })
    expect(outs()[1]).toContain('toward slice 100')
    expect(outs()[1]).toContain('(animating)')
    button('replay').click()
    await vi.waitFor(() => expect(tools.replay()?.trace.target).toBe(5))
    expect(api.lookups).toHaveBeenCalledTimes(2)
  })
  it('with reduced motion, describes a still path instead of an animation', async () => {
    const { button, outs, tools } = setup({}, true)
    button('replay').click()
    await vi.waitFor(() => expect(tools.replay()).toBeDefined())
    expect(outs()[1]).not.toContain('(animating)')
  })
  it('says so when no lookup has finished yet, or the request fails', async () => {
    const a = setup({ lookups: async () => [] })
    a.button('replay').click()
    await vi.waitFor(() => expect(a.outs()[1]).toContain('No lookup has finished yet'))
    expect(a.tools.replay()).toBeUndefined()
    const b = setup({ lookups: async () => { throw new Error('x') } })
    b.button('replay').click()
    await vi.waitFor(() => expect(b.outs()[1]).toContain('Could not load recent lookups'))
  })
  it('hands saving to the ring, and Escape steps back: replay, then the key, then the tools', async () => {
    const { tools, button, onSave, root } = setup()
    button('save image').click()
    expect(onSave).toHaveBeenCalledOnce()
    const details = root.querySelector('details')!
    details.open = true
    button('replay').click()
    await vi.waitFor(() => expect(tools.replay()).toBeDefined())
    tools.setKey(ih, { quiet: true })
    const esc = () => details.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    esc()
    expect(tools.replay()).toBeUndefined()
    expect(tools.key()).toBe(ih)
    esc()
    expect(tools.key()).toBeUndefined()
    expect(details.open).toBe(true)
    esc()
    expect(details.open).toBe(false)
  })
  it('is a disclosure with a help link, and removes itself', () => {
    const { root, tools } = setup()
    expect(root.querySelector('details.ring-tools > summary')!.textContent).toBe('Ring tools')
    expect(root.querySelector('a.help[href="#learn/keyspace"]')).not.toBeNull()
    tools.destroy()
    expect(root.querySelector('.ring-tools')).toBeNull()
  })
  it('toggles keyspace halo readout cleanly', async () => {
    const { tools, button, outs, api } = setup({
      keyspace: vi.fn(async () => ({ at: 1, nodes, skewScore: 12, cv: 0.12, hotSlices: [180] })),
    })
    const haloBtn = button('halo')
    expect(tools.halo()).toBeUndefined()
    haloBtn.click()
    await vi.waitFor(() => expect(outs()[2]).toContain('Density skew 12/100'))
    expect(outs()[2]).toContain('1 hot slice')
    expect(tools.halo()?.hotSlices).toEqual([180])
    expect(api.keyspace).toHaveBeenCalledTimes(1)
    haloBtn.click()
    expect(tools.halo()).toBeUndefined()
  })

  it('hashes arbitrary phrases with SHA-1 and offers an inline hash action on non-hex input', async () => {
    const { tools, input, submit, button, outs, onKey } = setup()
    input.value = 'linux-mint'
    submit()
    expect(outs()[0]).toContain('not an infohash')
    button('with SHA-1').click()
    await vi.waitFor(() => expect(outs()[0]).toContain('SHA-1(“linux-mint”)'))
    expect(tools.key()).toHaveLength(40)
    expect(onKey).toHaveBeenCalledWith(tools.key())

    input.value = 'abc'
    button('# hash').click()
    await vi.waitFor(() => expect(tools.key()).toBe('a9993e364706816aba3e25717850c26c9cd0d89d'))
    expect(button('specimen').hidden).toBe(false)
  })

  it('reveals and syncs the sound mode selector when sound is toggled on', async () => {
    const { root, button } = setup()
    const row = root.querySelector<HTMLElement>('.ring-sound-row')!
    const sel = root.querySelector<HTMLSelectElement>('select[aria-label="Sound mode"]')!
    expect(row.hidden).toBe(true)
    expect(sel.options.length).toBe(8)
    const soundBtn = button('sound:')
    const AudioCtx = vi.fn(function AudioCtx(this: Record<string, unknown>) {
      this.state = 'running'
      this.currentTime = 0
      this.destination = {}
      this.close = vi.fn(async () => {})
      this.createOscillator = () => ({ type: 'sine', frequency: { setValueAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() }, connect: vi.fn(), start: vi.fn(), stop: vi.fn() })
      this.createGain = () => ({ gain: { setValueAtTime: vi.fn(), setTargetAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() }, connect: vi.fn() })
    })
    vi.stubGlobal('AudioContext', AudioCtx)
    try {
      soundBtn.click()
      await vi.waitFor(() => expect(row.hidden).toBe(false))
      expect(getSettings().soundEnabled).toBe(true)
      sel.value = 'morse'
      sel.dispatchEvent(new Event('change'))
      expect(getSettings().soundMode).toBe('morse')
      soundBtn.click()
      expect(row.hidden).toBe(true)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('does not toggle sound on when toggling halo off even if soundEnabled was stale', async () => {
    localStorage.setItem('dhtviz.settings.v1', JSON.stringify({ halo: true, soundEnabled: true }))
    initSettings()
    const { root, button } = setup()
    const haloBtn = button('halo:')
    const soundBtn = button('sound:')
    expect(haloBtn.getAttribute('aria-pressed')).toBe('true')
    expect(soundBtn.getAttribute('aria-pressed')).toBe('false')
    haloBtn.click()
    await new Promise(r => setTimeout(r, 20))
    expect(haloBtn.getAttribute('aria-pressed')).toBe('false')
    expect(soundBtn.getAttribute('aria-pressed')).toBe('false')
    expect(root.querySelector<HTMLElement>('.ring-sound-row')!.hidden).toBe(true)
  })
})
