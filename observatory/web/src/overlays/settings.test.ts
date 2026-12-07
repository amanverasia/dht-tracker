// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getSettings, initSettings } from '../settings'
import { show } from './settings'

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  delete document.documentElement.dataset.theme
  delete document.documentElement.dataset.palette
  delete document.documentElement.dataset.font
  localStorage.clear()
  initSettings()
})

afterEach(() => {
  document.body.replaceChildren()
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe('Settings overlay', () => {
  it('switches themes, system pair, toggles observatory features and time format', () => {
    const onClose = vi.fn()
    show('appearance', { onClose })
    const dlg = document.querySelector('dialog[open]')!
    expect(dlg).not.toBeNull()

    const vtBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('VT320'))!
    vtBtn.click()
    expect(getSettings().theme).toBe('vt320')
    expect(document.documentElement.dataset.palette).toBe('vt320')

    const monoFontBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Terminal Mono'))!
    monoFontBtn.click()
    expect(getSettings().font).toBe('mono')
    expect(document.documentElement.dataset.font).toBe('mono')

    const obsTab = [...dlg.querySelectorAll('[role="tab"]')].find(b => b.textContent === 'Observatory') as HTMLButtonElement
    obsTab.click()
    expect(getSettings().seismograph).toBe(false)
    const rows = [...dlg.querySelectorAll('.toggle-row')]
    const seismoRow = rows.find(r => r.textContent?.includes('Ink-drum seismograph'))!
    seismoRow.querySelector('button')!.click()
    expect(getSettings().seismograph).toBe(true)

    const timeTab = [...dlg.querySelectorAll('[role="tab"]')].find(b => b.textContent === 'Time') as HTMLButtonElement
    timeTab.click()
    const swatchBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Swatch'))!
    swatchBtn.click()
    expect(getSettings().timeFormat).toBe('swatch')
    expect(dlg.textContent).toContain('@')

    const soundTab = [...dlg.querySelectorAll('[role="tab"]')].find(b => b.textContent === 'Sound') as HTMLButtonElement
    soundTab.click()
    const sonarBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Deep sonar'))!
    sonarBtn.click()
    expect(getSettings().soundMode).toBe('sonar')
    const calmBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Calm'))!
    calmBtn.click()
    expect(getSettings().soundDensity).toBe('calm')
    const lowBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Low'))!
    lowBtn.click()
    expect(getSettings().soundPitch).toBe('low')
    const chordsBtn = [...dlg.querySelectorAll('button')].find(b => b.textContent?.includes('Lookup chords'))!
    chordsBtn.click()
    expect(getSettings().soundEvents).toBe('chords')
    expect(dlg.textContent).toContain('Sound mode')
    expect(dlg.textContent).toContain('Test sound')
  })
})
