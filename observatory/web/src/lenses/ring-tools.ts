import { getKeyspace, getLookups, search } from '../api'
import { h } from '../dom'
import { clip } from '../format'
import { helpLink } from '../help'
import { SOUND_MODE_LABELS, SOUND_MODES, type SoundMode, getSettings, updateSettings } from '../settings'
import { cssVar } from '../theme'
import type { Keyspace, LookupTrace, Torrent } from '../types'
import { describeKey, neighbourhood, parseKey, sliceOf } from './keyspace'
import { summary } from './replay'
import { sha1Hex } from './sha1'
import type { Soundscape } from './sound'

// The Ring tools: a small disclosure over the ring with a field to place any
// infohash on it, hash arbitrary text via SHA-1, replay a recent lookup,
// export a specimen card, and toggle halo / stereo radio soundscape.

export interface Api {
  keyspace(): Promise<Keyspace>
  lookups(): Promise<LookupTrace[]>
  torrent(ih: string): Promise<Torrent | null>
}

export const defaultApi: Api = {
  keyspace: () => getKeyspace(),
  lookups: () => getLookups().then(r => r.lookups),
  // Whether we hold a torrent: an exact infohash search, which answers an empty
  // list (not a 404 that the browser logs) when we do not, and shows a masked
  // row as masked like everywhere else.
  torrent: ih => search(ih, '', undefined, 1).then(list => list.find(t => t.infohash === ih) ?? null),
}

export interface Highlight { key: string; slice: number; radius: number }
export interface Replay { trace: LookupTrace; start: number }

export interface RingTools {
  el: HTMLDetailsElement
  highlight(): Highlight | undefined
  replay(): Replay | undefined
  halo(): Keyspace | undefined
  playSlice(slice: number, kind: 'tick' | 'chord', sizeBytes?: number): void
  key(): string | undefined
  // setKey places a key on the ring (undefined clears it).
  setKey(hex: string | undefined, opts?: { quiet?: boolean; phrase?: string }): void
  destroy(): void
}

export interface Deps {
  api?: Api
  reduced: () => boolean
  onKey: (hex: string | undefined) => void
  onSave: () => void
  onKiosk?: () => void
  now?: () => number
}

const RADIUS = 2

export function mountRingTools(root: HTMLElement, deps: Deps): RingTools {
  const api = deps.api ?? defaultApi
  const now = deps.now ?? (() => performance.now())
  let key: string | undefined
  let slice = -1
  let replay: Replay | undefined
  let haloData: Keyspace | undefined
  let haloOn = false
  let sound: Soundscape | null = null
  let soundOn = false
  let next = 0
  let seq = 0
  let haloTimer: ReturnType<typeof setInterval> | undefined
  let activePhrase: string | undefined
  let activeNodes: number[] = new Array<number>(360).fill(0)
  let activeNodesNear = 0
  let activeTotalNodes = 0
  let activeTorrent: Torrent | null = null

  const input = h('input', { type: 'text', 'aria-label': 'Infohash or magnet link to place on the ring', placeholder: 'infohash, magnet, or text to hash', autocomplete: 'off', spellcheck: false, maxlength: 2000 })
  const find = h('button', { type: 'submit' }, 'find')
  const hashBtn = h('button', { type: 'button', title: 'Hash arbitrary phrase via SHA-1 to pin it on the ring' }, '# hash')
  const clear = h('button', { type: 'button', hidden: true }, 'clear')
  const form = h('form', { class: 'ring-key' }, input, find, hashBtn, clear)
  const keyOut = h('p', { class: 'ring-out', role: 'status' })
  const replayBtn = h('button', { type: 'button' }, '↻ replay a lookup')
  const haloBtn = h('button', { type: 'button', class: 'ring-toggle', 'aria-pressed': 'false' }, '◎ halo: off')
  const soundBtn = h('button', { type: 'button', class: 'ring-toggle', 'aria-pressed': 'false' }, '♪ sound: off')
  const specBtn = h('button', { type: 'button', hidden: true }, '⤓ specimen')
  const saveBtn = h('button', { type: 'button' }, '⤓ save image')
  const kioskBtn = deps.onKiosk ? h('button', { type: 'button' }, '⛶ kiosk') : null
  const modeSelect = h('select', { 'aria-label': 'Sound mode' },
    ...SOUND_MODES.map(m => h('option', { value: m }, SOUND_MODE_LABELS[m].label)),
  ) as HTMLSelectElement
  const soundRow = h('div', { class: 'ring-sound-row', hidden: true },
    h('label', { class: 'label' }, 'Mode'),
    modeSelect,
    h('a', { href: '#settings/sound', class: 'action-link' }, 'audio settings'),
  )
  const replayOut = h('p', { class: 'ring-out', role: 'status' })
  const haloOut = h('p', { class: 'ring-out', role: 'status' })
  const body = h('div', { class: 'ring-tools-body' }, form, keyOut,
    h('div', { class: 'ring-tool-row ring-tool-primary' }, replayBtn, haloBtn, soundBtn),
    h('div', { class: 'ring-tool-row ring-tool-secondary' }, saveBtn, kioskBtn, specBtn, helpLink('keyspace', 'the ring tools')),
    soundRow,
    replayOut, haloOut)
  const el = h('details', { class: 'ring-tools' }, h('summary', {}, 'Ring tools'), body)
  root.append(el)

  const refreshHalo = () => {
    api.keyspace().then(k => {
      if (!haloOn || !el.isConnected) return
      haloData = k
      const score = k.skewScore ?? 0
      const cv = (k.cv ?? 0).toFixed(2)
      const hotN = k.hotSlices?.length ?? 0
      haloOut.textContent = hotN > 0
        ? `Density skew ${score}/100 (CV ${cv}) · ${hotN} hot slice${hotN === 1 ? '' : 's'}`
        : `Density skew ${score}/100 (CV ${cv}) · keyspace uniform`
    }).catch(() => {
      if (haloOn && el.isConnected) haloOut.textContent = 'Node density unavailable right now.'
    })
  }

  const applyHalo = (nextOn: boolean) => {
    if (nextOn === haloOn) return
    haloOn = nextOn
    haloBtn.setAttribute('aria-pressed', String(haloOn))
    haloBtn.textContent = haloOn ? '◎ halo: on' : '◎ halo: off'
    if (haloOn) {
      refreshHalo()
      haloTimer = setInterval(() => { if (!document.hidden && haloOn) refreshHalo() }, 15_000)
    } else {
      clearInterval(haloTimer)
      haloTimer = undefined
      haloData = undefined
      haloOut.textContent = ''
    }
  }

  haloBtn.addEventListener('click', () => {
    applyHalo(!haloOn)
    updateSettings({ halo: haloOn })
  })

  const syncSoundBtn = () => {
    soundBtn.setAttribute('aria-pressed', String(soundOn))
    soundBtn.textContent = soundOn ? '♪ sound: on' : '♪ sound: off'
    soundRow.hidden = !soundOn
    modeSelect.value = getSettings().soundMode
  }

  const soundCfg = () => {
    const s = getSettings()
    return {
      mode: s.soundMode,
      stereo: s.soundStereo,
      volume: s.soundVolume,
      density: s.soundDensity,
      pitch: s.soundPitch,
      events: s.soundEvents,
    }
  }

  modeSelect.addEventListener('change', () => {
    const mode = modeSelect.value as SoundMode
    updateSettings({ soundMode: mode })
    sound?.configure(soundCfg())
    sound?.playSlice(90, 'tick', 1_000_000_000, true)
  })

  let lastSoundSetting = getSettings().soundEnabled

  const setSoundSetting = (enabled: boolean) => {
    lastSoundSetting = enabled
    updateSettings({ soundEnabled: enabled })
  }

  const ensureSoundOn = () => {
    if (!sound) {
      soundBtn.disabled = true
      void import('./sound').then(m => {
        if (!el.isConnected) return
        sound = m.createSoundscape(soundCfg())
        soundOn = sound.toggle()
        syncSoundBtn()
        setSoundSetting(soundOn)
      }).finally(() => { soundBtn.disabled = false })
      return
    }
    sound.configure(soundCfg())
    if (!soundOn) soundOn = sound.toggle()
    syncSoundBtn()
    setSoundSetting(soundOn)
  }

  soundBtn.addEventListener('click', () => {
    if (!soundOn) { ensureSoundOn(); return }
    soundOn = sound ? sound.toggle() : false
    syncSoundBtn()
    setSoundSetting(soundOn)
  })

  const onSettings = () => {
    const s = getSettings()
    if (s.halo !== haloOn) applyHalo(s.halo)
    const soundSettingChanged = s.soundEnabled !== lastSoundSetting
    lastSoundSetting = s.soundEnabled
    sound?.configure(soundCfg())
    syncSoundBtn()
    if (soundSettingChanged) {
      if (s.soundEnabled && !soundOn) ensureSoundOn()
      else if (!s.soundEnabled && soundOn) {
        soundOn = sound ? sound.toggle() : false
        syncSoundBtn()
      }
    }
  }
  window.addEventListener('settingschange', onSettings)
  if (getSettings().halo) applyHalo(true)
  syncSoundBtn()

  if (kioskBtn && deps.onKiosk) kioskBtn.addEventListener('click', () => deps.onKiosk?.())

  const setKey: RingTools['setKey'] = (hex, opts) => {
    const my = ++seq
    key = hex
    activePhrase = opts?.phrase
    activeTorrent = null
    clear.hidden = !hex
    specBtn.hidden = !hex
    if (!hex) {
      slice = -1
      keyOut.textContent = ''
      input.value = ''
      if (!opts?.quiet) deps.onKey(undefined)
      return
    }
    slice = sliceOf(hex)
    if (!opts?.phrase) input.value = hex
    const prefix = opts?.phrase ? `SHA-1(“${clip(opts.phrase, 28)}”) → 0x${hex.slice(0, 6)}… ` : `0x${hex.slice(0, 4)}… `
    keyOut.textContent = `${prefix}is in slice ${slice} of 360. Counting nodes around it…`
    if (!opts?.quiet) deps.onKey(hex)
    // Alive nodes around the slice, then whether we hold the torrent: both
    // from what the site already has.
    const nodes = api.keyspace().then(k => {
      if (my === seq) {
        activeNodes = k.nodes
        const info = neighbourhood(k.nodes, slice, RADIUS)
        activeNodesNear = info.near
        activeTotalNodes = info.total
      }
      return describeKey(neighbourhood(k.nodes, slice, RADIUS), hex)
    }).catch(() => `0x${hex.slice(0, 4)}… is in slice ${slice} of 360 (node counts are unavailable right now).`)
    const stored = api.torrent(hex).then(t => {
      if (my === seq) activeTorrent = t
      return t === null ? 'We do not have this torrent in the 48-hour window.' : t.masked ? 'We have this torrent; its title is hidden.' : `We have this torrent: “${t.name}”.`
    }).catch(() => 'Could not check whether we have this torrent.')
    void Promise.all([nodes, stored]).then(([a, b]) => {
      if (my === seq && key === hex) {
        keyOut.textContent = opts?.phrase ? `SHA-1(“${clip(opts.phrase, 28)}”): ${a} ${b}` : `${a} ${b}`
      }
    })
  }

  const hashPhrase = (phrase: string) => {
    const trimmed = phrase.trim()
    if (!trimmed) return
    el.open = true
    setKey(sha1Hex(trimmed), { phrase: trimmed })
  }

  hashBtn.addEventListener('click', () => hashPhrase(input.value))

  form.addEventListener('submit', e => {
    e.preventDefault()
    const text = input.value.trim()
    if (!text) { setKey(undefined); return }
    const hex = parseKey(text)
    if (!hex) {
      const hashOffer = h('button', { type: 'button', class: 'btn-inline' }, `Hash “${clip(text, 20)}” with SHA-1 →`)
      hashOffer.addEventListener('click', () => hashPhrase(text))
      keyOut.replaceChildren(
        'That is not an infohash: paste 40 hex characters, a 32-character base32 hash, or a magnet link. ',
        hashOffer,
      )
      return
    }
    setKey(hex)
  })
  clear.addEventListener('click', () => { setKey(undefined); input.focus() })

  specBtn.addEventListener('click', () => {
    if (!key || slice < 0) return
    const curKey = key
    const curSlice = slice
    specBtn.disabled = true
    void import('./specimen').then(m => m.downloadSpecimen({
      key: curKey,
      slice: curSlice,
      phrase: activePhrase,
      nodes: activeNodes,
      nodesNear: activeNodesNear,
      totalNodes: activeTotalNodes,
      torrentName: activeTorrent?.name,
      masked: activeTorrent?.masked,
      size: activeTorrent?.size,
      seeders: activeTorrent?.seeders,
      leechers: activeTorrent?.leechers,
      at: new Date(),
      colors: {
        bg: cssVar('--bg') || '#f4f1ea',
        ink: cssVar('--ink') || '#1c1b19',
        muted: cssVar('--muted') || '#6b665c',
        rust: cssVar('--rust') || '#c2410c',
        blue: cssVar('--blue') || '#2b4c7e',
        hair: cssVar('--hair') || '#d8d2c4',
      },
    })).finally(() => { specBtn.disabled = false })
  })

  replayBtn.addEventListener('click', () => {
    replayBtn.disabled = true
    api.lookups().then(list => {
      const trace = list.length ? list[next++ % list.length] : undefined
      if (!trace) {
        replay = undefined
        replayOut.textContent = 'No lookup has finished yet. One appears within a minute or so of the crawler starting.'
        return
      }
      replay = { trace, start: now() }
      replayOut.textContent = `${summary(trace)}${deps.reduced() ? '' : ' (animating)'}`
    }).catch(() => { replayOut.textContent = 'Could not load recent lookups. Try again in a moment.' })
      .finally(() => { replayBtn.disabled = false })
  })
  saveBtn.addEventListener('click', () => deps.onSave())
  // Escape inside the field empties it first, then closes the tools.
  el.addEventListener('keydown', e => {
    if (e.key !== 'Escape' || !el.open) return
    if (replay) { replay = undefined; replayOut.textContent = ''; e.stopPropagation(); return }
    if (key) { setKey(undefined); e.stopPropagation(); return }
    el.open = false
    el.querySelector('summary')?.focus()
  })

  return {
    el, setKey,
    highlight: () => (key && slice >= 0 ? { key, slice, radius: RADIUS } : undefined),
    replay: () => replay,
    halo: () => haloData,
    playSlice: (s, kind, sizeBytes) => { if (soundOn) sound?.playSlice(s, kind, sizeBytes) },
    key: () => key,
    destroy() {
      seq++
      clearInterval(haloTimer)
      window.removeEventListener('settingschange', onSettings)
      sound?.destroy()
      el.remove()
    },
  }
}
