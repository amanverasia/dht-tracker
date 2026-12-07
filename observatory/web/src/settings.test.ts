// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { type DEFAULT_SETTINGS, STORAGE_KEY, getSettings, initSettings, updateSettings } from './settings'

beforeEach(() => {
  vi.resetModules()
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  delete document.documentElement.dataset.theme
  delete document.documentElement.dataset.palette
  delete document.documentElement.dataset.font
  localStorage.clear()
})

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe('settings store', () => {
  it('migrates legacy theme preference cleanly', () => {
    localStorage.setItem('theme', 'dark')
    const s = initSettings()
    expect(s.theme).toBe('midnight')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.dataset.palette).toBeUndefined()
  })

  it('applies custom CRT palettes and mono font attributes', () => {
    initSettings()
    const onTheme = vi.fn()
    const onSettings = vi.fn()
    window.addEventListener('themechange', onTheme)
    window.addEventListener('settingschange', onSettings)

    const next = updateSettings({ theme: 'vt320', font: 'mono', timeFormat: 'swatch' })
    expect(next.theme).toBe('vt320')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.dataset.palette).toBe('vt320')
    expect(document.documentElement.dataset.font).toBe('mono')
    expect(onTheme).toHaveBeenCalledTimes(1)
    expect(onSettings).toHaveBeenCalledTimes(1)

    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Partial<typeof DEFAULT_SETTINGS>
    expect(saved.theme).toBe('vt320')
    expect(saved.timeFormat).toBe('swatch')
  })

  it('tracks custom systemLight/systemDark pairs when theme is system', () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
    initSettings()
    updateSettings({ theme: 'system', systemDark: 'phosphor' })
    expect(getSettings().theme).toBe('system')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.dataset.palette).toBe('phosphor')
  })

  it('sanitizes out-of-range values back to defaults', () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ theme: 'invalid', soundVolume: 9, soundMode: 'nope', soundDensity: 'extreme', soundPitch: 'ultra', soundEvents: 'bad', timeFormat: 'nope' }))
    const s = initSettings()
    expect(s.theme).toBe('system')
    expect(s.soundVolume).toBe(1)
    expect(s.soundMode).toBe('pentatonic')
    expect(s.soundDensity).toBe('balanced')
    expect(s.soundPitch).toBe('mid')
    expect(s.soundEvents).toBe('all')
    expect(s.timeFormat).toBe('relative')
  })

  it('always starts muted on init and never persists soundEnabled=true to storage', () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ soundEnabled: true, soundMode: 'sonar', halo: true }))
    const init = initSettings()
    expect(init.soundEnabled).toBe(false)
    expect(init.soundMode).toBe('sonar')
    expect(init.halo).toBe(true)

    const next = updateSettings({ soundEnabled: true, soundMode: 'sonar', soundDensity: 'calm', soundPitch: 'low', soundEvents: 'chords' })
    expect(next.soundEnabled).toBe(true)
    expect(next.soundMode).toBe('sonar')
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Partial<typeof DEFAULT_SETTINGS>
    expect(saved.soundEnabled).toBe(false)
    expect(saved.soundMode).toBe('sonar')
    expect(saved.soundDensity).toBe('calm')
    expect(saved.soundPitch).toBe('low')
    expect(saved.soundEvents).toBe('chords')
  })
})
