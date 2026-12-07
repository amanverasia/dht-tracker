import { h } from '../dom'
import { formatTimestamp } from '../format'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import {
  DARK_PALETTES, LIGHT_PALETTES, SOUND_DENSITIES, SOUND_EVENTS, SOUND_MODE_LABELS, SOUND_MODES, SOUND_PITCHES, TIME_FORMATS,
  getSettings, updateSettings, type DarkPalette, type FontChoice, type LightPalette, type Palette,
  type SoundDensity, type SoundEvents, type SoundPitch, type ThemeChoice, type TimeFormat,
} from '../settings'

export type SettingsTab = 'appearance' | 'observatory' | 'sound' | 'time'

const TABS: { id: SettingsTab; label: string }[] = [
  { id: 'appearance', label: 'Appearance' },
  { id: 'observatory', label: 'Observatory' },
  { id: 'sound', label: 'Sound' },
  { id: 'time', label: 'Time' },
]

const THEME_META: Record<ThemeChoice, { label: string; icon: string }> = {
  system: { label: 'System', icon: '◐' },
  paper: { label: 'Paper (Light)', icon: '☼' },
  midnight: { label: 'Midnight (Dark)', icon: '☾' },
  lcd: { label: 'LCD Pocket', icon: '▦' },
  vt320: { label: 'VT320 Amber', icon: '▤' },
  phosphor: { label: 'Phosphor CRT', icon: '▸' },
  blueprint: { label: 'Blueprint', icon: '⌗' },
  mono: { label: 'Mono Ink', icon: '◼' },
}

const DENSITY_LABELS: Record<SoundDensity, string> = {
  calm: 'Calm (sparse)',
  balanced: 'Balanced',
  busy: 'Busy (dense)',
}

const PITCH_LABELS: Record<SoundPitch, string> = {
  low: 'Low (-1 oct)',
  mid: 'Mid (concert)',
  high: 'High (+5th)',
}

const EVENT_LABELS: Record<SoundEvents, string> = {
  all: 'All activity',
  torrents: 'Torrents only',
  chords: 'Lookup chords',
}

const TIME_LABELS: Record<TimeFormat, { label: string }> = {
  relative: { label: 'Relative (4m ago)' },
  datetime: { label: 'Local DateTime' },
  utc: { label: 'UTC Clock' },
  unix: { label: 'Unix Epoch' },
  swatch: { label: 'Swatch .beats' },
}

function segBtn(label: string, pressed: boolean, onClick: () => void): HTMLButtonElement {
  const b = h('button', { type: 'button', class: 'seg-btn', 'aria-pressed': String(pressed) }, pressed ? `${label} ✓` : label)
  b.addEventListener('click', onClick)
  return b
}

function toggleRow(title: string, sub: string, value: boolean, onToggle: (next: boolean) => void): HTMLElement {
  const btn = segBtn(value ? 'On' : 'Off', value, () => onToggle(!value))
  return h('div', { class: 'toggle-row' },
    h('div', { class: 'toggle-info' }, h('div', { class: 'toggle-title' }, title), h('div', { class: 'toggle-sub' }, sub)),
    btn,
  )
}

export function show(initialTab: SettingsTab = 'appearance', hooks: { onClose: () => void } = { onClose: () => {} }) {
  let tab: SettingsTab = initialTab
  const panel = openPanel({
    id: 'settings',
    title: 'Settings',
    isOwn: hash => parseHash(hash).overlay?.kind === 'settings',
    onClose: hooks.onClose,
  })
  panel.dialog.classList.add('settings-dialog')

  const render = () => {
    if (!panel.dialog.isConnected) return
    const s = getSettings()
    const tabBar = h('div', { class: 'settings-tabs', role: 'tablist', 'aria-label': 'Settings sections' },
      ...TABS.map(t => {
        const b = h('button', { type: 'button', role: 'tab', 'aria-selected': String(t.id === tab), 'aria-pressed': String(t.id === tab) }, t.label)
        b.addEventListener('click', () => { tab = t.id; render() })
        return b
      }),
    )

    const nodes: HTMLElement[] = [tabBar]
    if (tab === 'appearance') {
      const choices: ThemeChoice[] = ['system', 'paper', 'midnight', 'lcd', 'vt320', 'phosphor', 'blueprint', 'mono']
      nodes.push(
        h('div', { class: 'settings-card' },
          h('h4', {}, 'Theme'),
          h('p', { class: 'settings-desc' }, 'Select your preferred instrument palette across every view, chart, and terminal.'),
          h('div', { class: 'seg-grid', role: 'group', 'aria-label': 'Theme' },
            ...choices.map(c => segBtn(`${THEME_META[c].icon} ${THEME_META[c].label}`, s.theme === c, () => { updateSettings({ theme: c }); render() })),
          ),
          h('span', { class: 'settings-sublabel' }, 'System mode pair (used when Theme is set to System):'),
          h('span', { class: 'settings-sublabel' }, 'Light mode'),
          h('div', { class: 'seg-grid' },
            ...LIGHT_PALETTES.map((p: LightPalette) => segBtn(`${THEME_META[p].icon} ${THEME_META[p].label}`, s.systemLight === p, () => { updateSettings({ systemLight: p }); render() })),
          ),
          h('span', { class: 'settings-sublabel' }, 'Dark mode'),
          h('div', { class: 'seg-grid' },
            ...DARK_PALETTES.map((p: DarkPalette) => segBtn(`${THEME_META[p].icon} ${THEME_META[p].label}`, s.systemDark === p, () => { updateSettings({ systemDark: p }); render() })),
          ),
        ),
        h('div', { class: 'settings-card' },
          h('h4', {}, 'Typeface'),
          h('p', { class: 'settings-desc' }, 'Switch headings between editorial serif print and pure monospace terminal typography.'),
          h('div', { class: 'seg-grid' },
            ...([['editorial', 'Aa Editorial Serif'], ['mono', '0x Terminal Mono']] as [FontChoice, string][]).map(([f, lbl]) =>
              segBtn(lbl, s.font === f, () => { updateSettings({ font: f }); render() }),
            ),
          ),
        ),
        h('div', { class: 'settings-preview' },
          h('span', {}, `Active theme: ${THEME_META[s.theme].label}`),
          h('span', { class: 'label' }, `0x9f4a.. · 312.4k nodes · ${THEME_META[s.theme === 'system' ? (document.documentElement.dataset.theme === 'dark' ? s.systemDark : s.systemLight) : (s.theme as Palette)].label}`),
        ),
      )
    } else if (tab === 'observatory') {
      nodes.push(
        h('div', { class: 'settings-card' },
          h('h4', {}, 'Visual overlays & live instruments'),
          h('p', { class: 'settings-desc' }, 'Control live astronomical layers, anomaly radar, and real-time recording instruments.'),
          toggleRow('Day/Night solar terminator', 'Show real-time solar twilight shadow across the world map and 48h timelapse.', s.terminator, v => { updateSettings({ terminator: v }); render() }),
          toggleRow('Ring density halo', 'Overlay the inner arc showing how alive nodes cluster around the 360 slices.', s.halo, v => { updateSettings({ halo: v }); render() }),
          toggleRow('Keyspace weather radar', 'Show a compact live anomaly bulletin below Ring tools with 1-click jump to hot slices.', s.weather, v => { updateSettings({ weather: v }); render() }),
          toggleRow('Ink-drum seismograph strip', 'Dock a live 4-channel scrolling telemetry strip with PNG tear-off capture.', s.seismograph, v => { updateSettings({ seismograph: v }); render() }),
          toggleRow('KRPC wire teletype indicator', 'Allow anonymised bencode wire streaming across the Wire Teletype & Terminal.', s.wire, v => { updateSettings({ wire: v }); render() }),
        ),
        h('p', { class: 'label' },
          h('a', { href: '#wire' }, 'Open KRPC wire teletype →'), ' · ',
          h('a', { href: '#almanac' }, 'Open DHT Broadsheet →'), ' · ',
          h('a', { href: '#tour' }, 'Guided tours →')),
      )
    } else if (tab === 'sound') {
      const vol = h('input', { type: 'range', min: '0', max: '100', value: String(Math.round(s.soundVolume * 100)), 'aria-label': 'Sound volume' }) as HTMLInputElement
      const volNum = h('span', { class: 'num' }, `${Math.round(s.soundVolume * 100)}%`)
      vol.addEventListener('input', () => {
        const pct = Number(vol.value)
        volNum.textContent = `${pct}%`
        updateSettings({ soundVolume: pct / 100 })
      })
      const testBtn = h('button', { type: 'button', class: 'btn-inline' }, '▶ Test sound')
      testBtn.addEventListener('click', () => {
        const cur = getSettings()
        void import('../lenses/sound').then(m => {
          const preview = m.createSoundscape({
            mode: cur.soundMode, stereo: cur.soundStereo, volume: cur.soundVolume,
            density: cur.soundDensity, pitch: cur.soundPitch, events: cur.soundEvents,
          })
          if (preview.setEnabled(true)) {
            preview.playSlice(270, 'tick', 2_000_000_000, true)
            setTimeout(() => preview.playSlice(0, 'chord', 500_000_000, true), 160)
            setTimeout(() => preview.playSlice(90, 'tick', 20_000_000, true), 320)
            setTimeout(() => preview.destroy(), 900)
          }
        })
      })
      nodes.push(
        h('div', { class: 'settings-card' },
          h('h4', {}, 'Radio Observatory soundscape'),
          h('p', { class: 'settings-desc' }, 'Synthesised locally in your browser via Web Audio; stays muted unless turned on.'),
          toggleRow('Audio output', 'Sonify live DHT queries, discovered infohashes, and Ring ticks.', s.soundEnabled, v => { updateSettings({ soundEnabled: v }); render() }),
          toggleRow('Stereo Ring panning', 'Map slice longitude across left and right stereo channels.', s.soundStereo, v => { updateSettings({ soundStereo: v }); render() }),
          h('span', { class: 'settings-sublabel' }, 'Sound mode'),
          h('div', { class: 'seg-grid' },
            ...SOUND_MODES.map(m => segBtn(SOUND_MODE_LABELS[m].label, s.soundMode === m, () => { updateSettings({ soundMode: m }); render() })),
          ),
          h('p', { class: 'toggle-sub', style: 'margin-top:8px' }, SOUND_MODE_LABELS[s.soundMode].desc),
          h('span', { class: 'settings-sublabel' }, 'Activity density'),
          h('div', { class: 'seg-grid' },
            ...SOUND_DENSITIES.map(d => segBtn(DENSITY_LABELS[d], s.soundDensity === d, () => { updateSettings({ soundDensity: d }); render() })),
          ),
          h('span', { class: 'settings-sublabel' }, 'Pitch register'),
          h('div', { class: 'seg-grid' },
            ...SOUND_PITCHES.map(p => segBtn(PITCH_LABELS[p], s.soundPitch === p, () => { updateSettings({ soundPitch: p }); render() })),
          ),
          h('span', { class: 'settings-sublabel' }, 'Events to sonify'),
          h('div', { class: 'seg-grid' },
            ...SOUND_EVENTS.map(ev => segBtn(EVENT_LABELS[ev], s.soundEvents === ev, () => { updateSettings({ soundEvents: ev }); render() })),
          ),
          h('span', { class: 'settings-sublabel' }, 'Gain'),
          h('div', { class: 'settings-range' }, vol, volNum, testBtn),
        ),
      )
    } else {
      const sampleSec = Math.floor(Date.now() / 1000) - 245
      nodes.push(
        h('div', { class: 'settings-card' },
          h('h4', {}, 'Time display'),
          h('p', { class: 'settings-desc' }, 'Choose how timestamps appear across the live torrent feed and headers.'),
          h('div', { class: 'seg-grid' },
            ...TIME_FORMATS.map(fmt => segBtn(TIME_LABELS[fmt].label, s.timeFormat === fmt, () => { updateSettings({ timeFormat: fmt }); render() })),
          ),
          h('div', { class: 'settings-preview', style: 'margin-top:12px' },
            h('span', {}, 'Sample feed timestamp (~4m ago):'),
            h('span', { class: 'num' }, formatTimestamp(sampleSec, s.timeFormat)),
          ),
        ),
      )
    }
    panel.body.replaceChildren(...nodes)
  }

  const onExtChange = () => { if (panel.dialog.isConnected) render() }
  window.addEventListener('settingschange', onExtChange)
  const origClose = panel.dialog.remove.bind(panel.dialog)
  panel.dialog.remove = () => {
    window.removeEventListener('settingschange', onExtChange)
    origClose()
  }
  render()
}
