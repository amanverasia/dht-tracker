export type LightPalette = 'paper' | 'lcd' | 'mono'
export type DarkPalette = 'midnight' | 'vt320' | 'phosphor' | 'blueprint'
export type Palette = LightPalette | DarkPalette
export type ThemeChoice = 'system' | Palette
export type FontChoice = 'editorial' | 'mono'
export type SoundMode = 'pentatonic' | 'minor' | 'geiger' | 'drone' | 'sonar' | 'morse' | 'pulsar' | 'teletype'
export type SoundDensity = 'calm' | 'balanced' | 'busy'
export type SoundPitch = 'low' | 'mid' | 'high'
export type SoundEvents = 'all' | 'torrents' | 'chords'
export type TimeFormat = 'relative' | 'datetime' | 'utc' | 'unix' | 'swatch'

export interface Settings {
  theme: ThemeChoice
  systemLight: LightPalette
  systemDark: DarkPalette
  font: FontChoice
  terminator: boolean
  halo: boolean
  weather: boolean
  seismograph: boolean
  wire: boolean
  soundEnabled: boolean
  soundMode: SoundMode
  soundStereo: boolean
  soundVolume: number
  soundDensity: SoundDensity
  soundPitch: SoundPitch
  soundEvents: SoundEvents
  timeFormat: TimeFormat
}

export const LIGHT_PALETTES: readonly LightPalette[] = ['paper', 'lcd', 'mono']
export const DARK_PALETTES: readonly DarkPalette[] = ['midnight', 'vt320', 'phosphor', 'blueprint']
export const ALL_PALETTES: readonly Palette[] = [...LIGHT_PALETTES, ...DARK_PALETTES]
export const SOUND_MODES: readonly SoundMode[] = ['pentatonic', 'minor', 'geiger', 'drone', 'sonar', 'morse', 'pulsar', 'teletype']
export const SOUND_DENSITIES: readonly SoundDensity[] = ['calm', 'balanced', 'busy']
export const SOUND_PITCHES: readonly SoundPitch[] = ['low', 'mid', 'high']
export const SOUND_EVENTS: readonly SoundEvents[] = ['all', 'torrents', 'chords']
export const TIME_FORMATS: readonly TimeFormat[] = ['relative', 'datetime', 'utc', 'unix', 'swatch']

export const SOUND_MODE_LABELS: Record<SoundMode, { label: string; desc: string }> = {
  pentatonic: { label: 'Pentatonic chimes', desc: 'Gentle C-major plucks scaled by slice and torrent size.' },
  minor: { label: 'Nocturne minor', desc: 'Warm detuned A-minor glass bells with long decay.' },
  geiger: { label: 'Geiger counter', desc: 'Crisp pulse ticks following live DHT activity.' },
  drone: { label: 'Harmonic fifths', desc: 'Soft continuous open-fifth drone with sine chimes.' },
  sonar: { label: 'Deep sonar', desc: 'Downward-gliding abyssal pings with faint echoes.' },
  morse: { label: 'Shortwave CW', desc: 'Radio carrier dot-dash motifs keyed to slice ID.' },
  pulsar: { label: 'Radio pulsar', desc: 'Fast double-blip radio telescope beacon bursts.' },
  teletype: { label: 'Teletype relay', desc: 'Mechanical ASR-33 solenoid clacks on each arrival.' },
}

export const STORAGE_KEY = 'dhtviz.settings.v1'

export const DEFAULT_SETTINGS: Settings = {
  theme: 'system',
  systemLight: 'paper',
  systemDark: 'midnight',
  font: 'editorial',
  terminator: true,
  halo: false,
  weather: true,
  seismograph: false,
  wire: true,
  soundEnabled: false,
  soundMode: 'pentatonic',
  soundStereo: true,
  soundVolume: 0.7,
  soundDensity: 'balanced',
  soundPitch: 'mid',
  soundEvents: 'all',
  timeFormat: 'relative',
}

export const isLightPalette = (p: string): p is LightPalette => (LIGHT_PALETTES as readonly string[]).includes(p)
export const isDarkPalette = (p: string): p is DarkPalette => (DARK_PALETTES as readonly string[]).includes(p)
export const isPalette = (p: string): p is Palette => isLightPalette(p) || isDarkPalette(p)

function parseStored(): Partial<Settings> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw) {
      const obj = JSON.parse(raw) as unknown
      if (obj && typeof obj === 'object') return obj as Partial<Settings>
    }
    const legacy = localStorage.getItem('theme')
    if (legacy === 'light') return { theme: 'paper' }
    if (legacy === 'dark') return { theme: 'midnight' }
  } catch { /* storage unavailable or corrupt */ }
  return {}
}

function sanitize(raw: Partial<Settings>): Settings {
  const d = DEFAULT_SETTINGS
  const theme: ThemeChoice = raw.theme === 'system' || (typeof raw.theme === 'string' && isPalette(raw.theme)) ? raw.theme : d.theme
  const systemLight: LightPalette = typeof raw.systemLight === 'string' && isLightPalette(raw.systemLight) ? raw.systemLight : d.systemLight
  const systemDark: DarkPalette = typeof raw.systemDark === 'string' && isDarkPalette(raw.systemDark) ? raw.systemDark : d.systemDark
  const font: FontChoice = raw.font === 'mono' || raw.font === 'editorial' ? raw.font : d.font
  const soundMode: SoundMode = typeof raw.soundMode === 'string' && (SOUND_MODES as readonly string[]).includes(raw.soundMode) ? (raw.soundMode as SoundMode) : d.soundMode
  const soundDensity: SoundDensity = typeof raw.soundDensity === 'string' && (SOUND_DENSITIES as readonly string[]).includes(raw.soundDensity) ? (raw.soundDensity as SoundDensity) : d.soundDensity
  const soundPitch: SoundPitch = typeof raw.soundPitch === 'string' && (SOUND_PITCHES as readonly string[]).includes(raw.soundPitch) ? (raw.soundPitch as SoundPitch) : d.soundPitch
  const soundEvents: SoundEvents = typeof raw.soundEvents === 'string' && (SOUND_EVENTS as readonly string[]).includes(raw.soundEvents) ? (raw.soundEvents as SoundEvents) : d.soundEvents
  const timeFormat: TimeFormat = typeof raw.timeFormat === 'string' && (TIME_FORMATS as readonly string[]).includes(raw.timeFormat) ? (raw.timeFormat as TimeFormat) : d.timeFormat
  const vol = typeof raw.soundVolume === 'number' && Number.isFinite(raw.soundVolume) ? Math.min(1, Math.max(0, raw.soundVolume)) : d.soundVolume
  return {
    theme,
    systemLight,
    systemDark,
    font,
    terminator: typeof raw.terminator === 'boolean' ? raw.terminator : d.terminator,
    halo: typeof raw.halo === 'boolean' ? raw.halo : d.halo,
    weather: typeof raw.weather === 'boolean' ? raw.weather : d.weather,
    seismograph: typeof raw.seismograph === 'boolean' ? raw.seismograph : d.seismograph,
    wire: typeof raw.wire === 'boolean' ? raw.wire : d.wire,
    soundEnabled: typeof raw.soundEnabled === 'boolean' ? raw.soundEnabled : d.soundEnabled,
    soundMode,
    soundStereo: typeof raw.soundStereo === 'boolean' ? raw.soundStereo : d.soundStereo,
    soundVolume: vol,
    soundDensity,
    soundPitch,
    soundEvents,
    timeFormat,
  }
}

let current: Settings = { ...DEFAULT_SETTINGS }

function prefersDark(): boolean {
  try {
    return typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: dark)').matches
  } catch {
    return false
  }
}

export function applySettingsDOM(s: Settings) {
  const el = document.documentElement
  const dark = prefersDark()
  const active: Palette = s.theme === 'system' ? (dark ? s.systemDark : s.systemLight) : s.theme
  const scheme: 'light' | 'dark' = isLightPalette(active) ? 'light' : 'dark'

  if (s.theme === 'system' && s.systemLight === 'paper' && s.systemDark === 'midnight') {
    delete el.dataset.theme
    delete el.dataset.palette
  } else {
    el.dataset.theme = scheme
    if (active === 'paper' || active === 'midnight') delete el.dataset.palette
    else el.dataset.palette = active
  }

  if (s.font === 'mono') el.dataset.font = 'mono'
  else delete el.dataset.font
}

function persist(s: Settings) {
  try {
    // Never persist soundEnabled=true across page reloads; Web Audio requires a
    // fresh user gesture and reloads should always start muted.
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ ...s, soundEnabled: false }))
    if (s.theme === 'system' && s.systemLight === 'paper' && s.systemDark === 'midnight') localStorage.removeItem('theme')
    else if (s.theme === 'paper') localStorage.setItem('theme', 'light')
    else if (s.theme === 'midnight') localStorage.setItem('theme', 'dark')
    else localStorage.removeItem('theme')
  } catch { /* storage blocked */ }
}

let listening = false

export function initSettings(): Settings {
  current = sanitize({ ...parseStored(), soundEnabled: false })
  applySettingsDOM(current)
  if (!listening && typeof matchMedia === 'function') {
    listening = true
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
      applySettingsDOM(current)
      window.dispatchEvent(new Event('themechange'))
      window.dispatchEvent(new Event('settingschange'))
    })
  }
  window.dispatchEvent(new Event('themechange'))
  return current
}

export function getSettings(): Settings {
  return current
}

export function updateSettings(patch: Partial<Settings>): Settings {
  const prev = current
  current = sanitize({ ...current, ...patch })
  persist(current)
  applySettingsDOM(current)
  const themeChanged = prev.theme !== current.theme || prev.systemLight !== current.systemLight || prev.systemDark !== current.systemDark || prev.font !== current.font
  window.dispatchEvent(new Event('settingschange'))
  if (themeChanged) window.dispatchEvent(new Event('themechange'))
  return current
}
