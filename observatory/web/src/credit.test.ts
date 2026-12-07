// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { creditNodes } from './credit'
import { openAbout } from './about'
import { mountStats } from './views/stats'
import { mountHud } from './hud/hud'
import { Store } from './store'

afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren() })

function expectCredit(el: ParentNode) {
  const credit = el.querySelector('.footer-credit, .about-credit, .stats-credit') ?? el
  const found = [...credit.querySelectorAll<HTMLAnchorElement>('a')]
  expect(found.map(a => a.getAttribute('href'))).toEqual([
    'https://amanverasia.com/', 'https://github.com/amanverasia/dht-tracker', 'https://estudely.com',
    'https://estudely.com/tools/', 'https://estudely.com/about/',
  ])
  expect(credit.querySelector('nav')?.getAttribute('aria-label')).toBe('Estudely')
  for (const a of found) {
    expect(a.target).toBe('_blank')
    expect(a.rel).toContain('noopener')
    expect(a.rel).toContain('noreferrer')
  }
}

describe('credit line', () => {
  it('links to the maker, GitHub and Estudely pages safely', () => {
    const p = document.createElement('div')
    p.append(...creditNodes())
    expect(p.textContent).toBe('made by Aman Verasia · GitHubAn Estudely toolAll toolsAbout Estudely')
    expectCredit(p)
  })
  it('appears in the HUD footer next to the DB-IP credit', () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    ;(globalThis as any).matchMedia ??= () => ({ matches: false, addEventListener() {}, removeEventListener() {} })
    const app = document.createElement('div')
    document.body.append(app)
    mountHud(app, new Store(), { lens: () => 'ring', onLens: vi.fn(), onSearch: vi.fn(), onAbout: vi.fn() })
    const footer = app.querySelector('.footer')!
    expectCredit(footer)
    expect(footer.textContent).toContain('IP geolocation by DB-IP')
    expect(footer.querySelector('.footer-credit')).not.toBeNull()
  })
  it('appears in the About overlay', () => {
    const dlg = openAbout()
    expectCredit(dlg)
    expect(dlg.textContent).toContain('made by Aman Verasia')
  })
  it('appears at the bottom of the Stats view, where the HUD footer is hidden', () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    const root = document.createElement('div')
    document.body.append(root)
    const view = mountStats(root, {})
    const credit = root.querySelector('.stats-view > .stats-credit')
    expect(credit).not.toBeNull()
    expectCredit(credit!)
    view.destroy()
  })
})
