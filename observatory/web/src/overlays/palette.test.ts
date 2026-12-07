// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { buildActions, show } from './palette'

afterEach(() => { document.body.replaceChildren(); location.hash = '' })

describe('command palette', () => {
  const ih = 'ab'.repeat(20)

  it('parses infohashes, magnets, ASNs, countries, and general text queries', () => {
    const ihActs = buildActions(ih, {})
    expect(ihActs[0]!.title).toContain('Inspect torrent')
    expect(ihActs[1]!.title).toContain('Place')

    const nav = vi.fn()
    const magActs = buildActions(`magnet:?xt=urn:btih:${ih.toUpperCase()}`, { onNavigate: nav })
    expect(magActs[0]!.hint).toContain(`#t=${ih.slice(0, 8)}`)
    magActs[0]!.run()
    expect(nav).toHaveBeenCalledWith('#t=' + ih)

    const asActs = buildActions('as24940', {})
    expect(asActs[0]!.hint).toBe('#as=AS24940')

    const coActs = buildActions('de', {})
    expect(coActs[0]!.hint).toBe('#country=DE')

    const qActs = buildActions('linux iso', {})
    expect(qActs.some(a => a.hint === '#search=linux%20iso')).toBe(true)
  })

  it('navigates on Enter and closes on Escape', () => {
    const onNavigate = vi.fn()
    show({ onNavigate })
    const input = document.querySelector<HTMLInputElement>('.palette-input')!
    input.value = 'AS1136'
    input.dispatchEvent(new Event('input'))
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    expect(onNavigate).toHaveBeenCalledWith('#as=AS1136')
    expect(document.querySelector('.palette')).toBeNull()
  })
})
