// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { aboutSeen, markAboutSeen, openAbout } from './about'

beforeEach(() => { try { localStorage.clear() } catch { /* ignore */ } })
afterEach(() => { document.body.replaceChildren() })

describe('about', () => {
  it('explains the site in sections, with a FAQ, glossary and contact link', () => {
    const dlg = openAbout()
    const text = dlg.textContent ?? ''
    for (const s of ['What is this?', 'Reading the Ring', 'Reading the Graph', 'The panels', 'The Stats view',
      'What we collect', 'Privacy and safety', 'Questions', 'Glossary', 'Who runs this']) {
      expect(text).toContain(s)
    }
    expect(dlg.querySelectorAll('details').length).toBeGreaterThanOrEqual(8)
    const join = dlg.querySelector<HTMLAnchorElement>('a[href="https://estudely.com/join-us"]')
    expect(join).not.toBeNull()
    expect(join!.rel).toContain('noopener')
    expect(dlg.querySelector('a[href="https://trace.esdy.cc/"]')).not.toBeNull()
    expect(dlg.querySelector('script')).toBeNull()
  })
  it('points visitors at the in-app report action', () => {
    const text = openAbout().textContent ?? ''
    expect(text).toContain('Report this torrent')
  })
  it('does not claim more than the heuristic safety checks deliver', () => {
    const text = openAbout().textContent ?? ''
    expect(text).not.toContain('dropped entirely')
    expect(text).not.toContain('never stored, never shown')
    expect(text).toContain('designed to drop')
    expect(text.match(/can miss some/g)?.length).toBe(2) // both the adult and the abuse check
  })
  it('opening twice reuses one overlay and close removes it', () => {
    const a = openAbout()
    const b = openAbout()
    expect(a).toBe(b)
    expect(document.querySelectorAll('dialog.about').length).toBe(1)
    a.close()
    expect(document.querySelector('dialog.about')).toBeNull()
  })
  it('remembers that the first-visit hint was dismissed', () => {
    expect(aboutSeen()).toBe(false)
    markAboutSeen()
    expect(aboutSeen()).toBe(true)
  })
})

describe('Back with About open (#51)', () => {
  afterEach(() => history.replaceState(null, '', '/'))
  it('closes the overlay when the URL moves off #about', async () => {
    history.replaceState(null, '', '/#about')
    const onClose = vi.fn()
    openAbout(onClose)
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    expect(document.querySelector('dialog.about')).not.toBeNull() // still #about
    history.replaceState(null, '', '/#ring') // what Back lands on
    window.dispatchEvent(new PopStateEvent('popstate'))
    expect(document.querySelector('dialog.about')).toBeNull()
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(location.hash).toBe('#ring')
  })
  it('stops listening once closed', () => {
    history.replaceState(null, '', '/#about')
    const onClose = vi.fn()
    openAbout(onClose).close()
    history.replaceState(null, '', '/#graph')
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})

describe('keyboard shortcuts in About (#56)', () => {
  it('lists the shortcuts', () => {
    const dlg = openAbout()
    expect(dlg.textContent).toContain('Keyboard shortcuts')
    const keys = [...dlg.querySelectorAll('kbd')].map(k => k.textContent)
    for (const k of ['/', 'r', 'g', 's', 't', 'p', '?']) expect(keys).toContain(k)
  })
})
