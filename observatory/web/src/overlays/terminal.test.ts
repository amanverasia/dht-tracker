// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { commandToEndpoint, show } from './terminal'

afterEach(() => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  location.hash = ''
})

describe('commandToEndpoint', () => {
  it('maps commands to terminal endpoints and curl equivalents', () => {
    expect(commandToEndpoint('status').path).toBe('/txt?plain=1&width=84')
    expect(commandToEndpoint('map').path).toBe('/map?plain=1')
    expect(commandToEndpoint('ring').path).toBe('/ring?plain=1')
    expect(commandToEndpoint('country de').path).toBe('/country/DE?plain=1')
    expect(commandToEndpoint('as 24940').path).toBe('/as/AS24940?plain=1')
    expect(commandToEndpoint('compare de jp').path).toBe('/compare/de/jp?plain=1')
    expect(commandToEndpoint('hash hello world').path).toBe('/hash/hello%20world?plain=1')
    expect(commandToEndpoint('search ubuntu 24').path).toBe('/search/ubuntu%2024?plain=1')
    expect(commandToEndpoint('recent software').path).toBe('/recent?plain=1&cat=software')
    expect(commandToEndpoint('metrics').path).toBe('/metrics.txt')
    expect(commandToEndpoint('wire').stream).toBe(true)
    expect(commandToEndpoint('unknown-cmd').local).toBe('help')
  })
})

describe('terminal overlay', () => {
  it('runs commands against fetch and navigates history cleanly', async () => {
    const fetchMock = vi.fn(async (url: string) => new Response(`OUTPUT FOR ${url}`, { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    location.hash = '#terminal/help'
    show('help', { onClose: () => {} })
    const out = document.querySelector<HTMLElement>('.term-out')
    await vi.waitFor(() => expect(out?.textContent).toContain('OUTPUT FOR /help?plain=1'))

    const input = document.querySelector<HTMLInputElement>('.term-input')
    const form = document.querySelector<HTMLFormElement>('.term-form')
    expect(input).not.toBeNull()
    expect(form).not.toBeNull()
    if (input && form) {
      input.value = 'hash abc'
      form.dispatchEvent(new Event('submit', { cancelable: true }))
      await vi.waitFor(() => expect(out?.textContent).toContain('/hash/abc?plain=1'))
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
      expect(input.value).toBe('hash abc')
    }
  })
})
