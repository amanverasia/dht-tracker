// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mountHud } from './hud/hud'
import { mountShell } from './shell'
import { Store } from './store'
import { must } from './must'

afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren(); history.replaceState(null, '', '/') })

const focusable = () => [...document.querySelectorAll<HTMLElement>('a[href], button, input, [tabindex]:not([tabindex="-1"])')]

describe('page shell (#29)', () => {
  function setup() {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    const app = document.createElement('div')
    document.body.append(app)
    const { main } = mountShell(app)
    // A lens puts its own controls in <main> (Stats tabs, for example).
    main.append(Object.assign(document.createElement('button'), { textContent: 'Network' }))
    mountHud(app, new Store(), { lens: () => 'stats', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn(), before: main })
    return { app, main }
  }

  it('has a main landmark holding the view', () => {
    const { main } = setup()
    expect(document.querySelectorAll('main').length).toBe(1)
    expect(main.id).toBe('lens')
  })

  it('reaches a skip link, then the top bar, before the view', () => {
    const { main } = setup()
    const order = focusable()
    expect(must(order[0]).classList.contains('skip-link')).toBe(true)
    expect(must(order[1]).closest('.topbar')).not.toBeNull()
    const firstInMain = order.findIndex(el => main.contains(el))
    const lastTopbar = order.map(el => !!el.closest('.topbar')).lastIndexOf(true)
    expect(firstInMain).toBeGreaterThan(lastTopbar)
  })

  it('skip link moves focus to the view without touching the URL', () => {
    const { main } = setup()
    const before = location.hash
    ;(document.querySelector('.skip-link') as HTMLAnchorElement).click()
    expect(document.activeElement).toBe(main)
    expect(location.hash).toBe(before)
  })
})
