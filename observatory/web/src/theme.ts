import { getSettings, initSettings, updateSettings } from './settings'

export type Mode = 'system' | 'light' | 'dark'

export function themeMode(): Mode {
  const t = getSettings().theme
  if (t === 'paper') return 'light'
  if (t === 'midnight') return 'dark'
  if (t === 'system') return 'system'
  return document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'
}

export function initTheme() {
  initSettings()
}

// cycleTheme goes system → light → dark → system and returns the new mode.
export function cycleTheme(): Mode {
  const cur = themeMode()
  const next: Mode = ({ system: 'light', light: 'dark', dark: 'system' } as const)[cur]
  if (next === 'system') updateSettings({ theme: 'system', systemLight: 'paper', systemDark: 'midnight' })
  else updateSettings({ theme: next === 'light' ? 'paper' : 'midnight' })
  return next
}

export function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}
