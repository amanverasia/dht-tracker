// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import script from '../public/theme-init.js?raw'

afterEach(() => {
  localStorage.clear()
  delete document.documentElement.dataset.theme
  delete document.documentElement.dataset.palette
  delete document.documentElement.dataset.font
})

describe('public/theme-init.js', () => {
  // Run it as the page does: as a classic <script>.
  const run = () => { const el = document.createElement('script'); el.textContent = script; document.head.append(el); el.remove() }
  it('applies a saved legacy theme', () => {
    localStorage.setItem('theme', 'dark')
    run()
    expect(document.documentElement.dataset.theme).toBe('dark')
  })
  it('applies saved v1 custom palette and mono font before first paint', () => {
    localStorage.setItem('dhtviz.settings.v1', JSON.stringify({ theme: 'vt320', font: 'mono' }))
    run()
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.dataset.palette).toBe('vt320')
    expect(document.documentElement.dataset.font).toBe('mono')
    expect('raw' in globalThis).toBe(false)
  })
  it('ignores junk and leaves no globals behind', () => {
    localStorage.setItem('theme', 'neon')
    run()
    expect(document.documentElement.dataset.theme).toBeUndefined()
    expect('t' in globalThis).toBe(false)
    expect('legacy' in globalThis).toBe(false)
  })
})
