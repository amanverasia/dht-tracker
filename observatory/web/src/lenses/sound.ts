import type { SoundDensity, SoundEvents, SoundMode, SoundPitch } from '../settings'
import { sliceAngle } from './ring-math'

// Opt-in ambient DHT Radio Observatory: muted by default, no AudioContext created
// until enabled, supporting multiple synth voices, density throttling, pitch
// registers, event filtering, stereo panning along the Ring's X-axis, and
// torrent-size pitch mapping.

const SCALE_HZ = [261.63, 293.66, 329.63, 392.0, 440.0, 523.25, 587.33, 659.25, 783.99, 880.0]
const MINOR_HZ = [220.0, 246.94, 261.63, 293.66, 329.63, 349.23, 392.0, 440.0, 493.88, 523.25]
const PITCH_MULT: Record<SoundPitch, number> = { low: 0.5, mid: 1, high: 1.5 }
const DENSITY_MULT: Record<SoundDensity, number> = { calm: 2.2, balanced: 1, busy: 0.45 }

export interface SoundConfig {
  mode: SoundMode
  stereo: boolean
  volume: number
  density: SoundDensity
  pitch: SoundPitch
  events: SoundEvents
}

export interface Soundscape {
  isOn(): boolean
  toggle(): boolean
  setEnabled(enabled: boolean): boolean
  configure(cfg: Partial<SoundConfig>): void
  playSlice(slice: number, kind: 'tick' | 'chord', sizeBytes?: number, force?: boolean): void
  destroy(): void
}

export function createSoundscape(initial?: Partial<SoundConfig>): Soundscape {
  let ctx: AudioContext | null = null
  let droneOscA: OscillatorNode | null = null
  let droneOscB: OscillatorNode | null = null
  let droneGain: GainNode | null = null
  let on = false
  let lastPlay = 0
  const cfg: SoundConfig = {
    mode: initial?.mode ?? 'pentatonic',
    stereo: initial?.stereo ?? true,
    volume: initial?.volume ?? 0.7,
    density: initial?.density ?? 'balanced',
    pitch: initial?.pitch ?? 'mid',
    events: initial?.events ?? 'all',
  }

  const getCtor = (): (new () => AudioContext) | undefined => {
    const w = window as unknown as { AudioContext?: new () => AudioContext; webkitAudioContext?: new () => AudioContext }
    return w.AudioContext ?? w.webkitAudioContext
  }

  const ensureContext = () => {
    if (ctx) return true
    const Ctor = getCtor()
    if (!Ctor) return false
    try {
      ctx = new Ctor()
      return true
    } catch {
      return false
    }
  }

  const stopDrone = () => {
    if (droneGain && ctx) {
      try { droneGain.gain.setTargetAtTime(0.0001, ctx.currentTime, 0.08) } catch { /* ignore */ }
    }
    for (const o of [droneOscA, droneOscB]) {
      if (o) { try { o.stop() } catch { /* ignore */ } }
    }
    droneOscA = null
    droneOscB = null
    droneGain = null
  }

  const syncDrone = () => {
    if (!on || cfg.mode !== 'drone' || !ctx) {
      stopDrone()
      return
    }
    const pm = PITCH_MULT[cfg.pitch]
    if (!droneOscA) {
      try {
        const gain = ctx.createGain()
        gain.gain.setValueAtTime(Math.max(0.0001, 0.015 * cfg.volume), ctx.currentTime)
        const a = ctx.createOscillator()
        const b = ctx.createOscillator()
        a.type = 'sine'
        b.type = 'sine'
        a.frequency.setValueAtTime(110 * pm, ctx.currentTime)
        b.frequency.setValueAtTime(164.81 * pm, ctx.currentTime) // open fifth
        a.connect(gain)
        b.connect(gain)
        gain.connect(ctx.destination)
        a.start()
        b.start()
        droneOscA = a
        droneOscB = b
        droneGain = gain
      } catch { /* audio node limit */ }
    } else {
      try { droneGain?.gain.setTargetAtTime(Math.max(0.0001, 0.015 * cfg.volume), ctx.currentTime, 0.1) } catch { /* ignore */ }
      try { droneOscA.frequency.setValueAtTime(110 * pm, ctx.currentTime) } catch { /* ignore */ }
      try { droneOscB?.frequency.setValueAtTime(164.81 * pm, ctx.currentTime) } catch { /* ignore */ }
    }
  }

  const connectOut = (node: AudioNode, slice: number) => {
    if (!ctx) return
    if (cfg.stereo && typeof ctx.createStereoPanner === 'function') {
      try {
        const pan = ctx.createStereoPanner()
        pan.pan.setValueAtTime(Math.max(-1, Math.min(1, Math.cos(sliceAngle(slice)))), ctx.currentTime)
        node.connect(pan)
        pan.connect(ctx.destination)
        return
      } catch { /* fallback mono */ }
    }
    node.connect(ctx.destination)
  }

  const tone = (slice: number, opts: { type: OscillatorType; hz: number; endHz?: number; start: number; attack: number; dur: number; peak: number }) => {
    if (!ctx) return
    const osc = ctx.createOscillator()
    const gain = ctx.createGain()
    osc.type = opts.type
    osc.frequency.setValueAtTime(opts.hz, opts.start)
    if (opts.endHz && typeof osc.frequency.exponentialRampToValueAtTime === 'function') {
      osc.frequency.exponentialRampToValueAtTime(Math.max(20, opts.endHz), opts.start + opts.dur * 0.65)
    }
    gain.gain.setValueAtTime(0.0001, opts.start)
    gain.gain.exponentialRampToValueAtTime(Math.max(0.0002, opts.peak), opts.start + opts.attack)
    gain.gain.exponentialRampToValueAtTime(0.0001, opts.start + opts.dur)
    osc.connect(gain)
    connectOut(gain, slice)
    osc.start(opts.start)
    osc.stop(opts.start + opts.dur + 0.02)
  }

  const setEnabled = (enabled: boolean): boolean => {
    if (!enabled) {
      on = false
      stopDrone()
      return false
    }
    if (!ensureContext()) return false
    if (ctx && ctx.state === 'suspended') void ctx.resume().catch(() => {})
    on = true
    syncDrone()
    return true
  }

  const sizeAdjustedHz = (baseHz: number, sizeBytes?: number): number => {
    let hz = baseHz * PITCH_MULT[cfg.pitch]
    if (sizeBytes && sizeBytes > 0) {
      const gb = sizeBytes / 1e9
      if (gb >= 8) hz *= 0.5
      else if (gb <= 0.05) hz *= 1.5
    }
    return hz
  }

  return {
    isOn: () => on,
    setEnabled,
    toggle: () => setEnabled(!on),
    configure(patch) {
      if (patch.mode) cfg.mode = patch.mode
      if (patch.stereo !== undefined) cfg.stereo = patch.stereo
      if (patch.volume !== undefined) cfg.volume = Math.min(1, Math.max(0, patch.volume))
      if (patch.density) cfg.density = patch.density
      if (patch.pitch) cfg.pitch = patch.pitch
      if (patch.events) cfg.events = patch.events
      syncDrone()
    },
    playSlice(slice: number, kind: 'tick' | 'chord', sizeBytes?: number, force = false) {
      if (!on || !ctx || cfg.volume <= 0) return
      if (!force) {
        if (cfg.events === 'torrents' && kind !== 'tick') return
        if (cfg.events === 'chords' && kind !== 'chord') return
        const baseGap = cfg.mode === 'geiger' || cfg.mode === 'teletype' ? 55 : cfg.mode === 'sonar' ? 240 : 150
        const minGap = baseGap * DENSITY_MULT[cfg.density]
        const nowMs = performance.now()
        if (nowMs - lastPlay < minGap) return
        lastPlay = nowMs
      }
      const scale = Math.max(0.1, cfg.volume)
      const pm = PITCH_MULT[cfg.pitch]
      try {
        const t0 = ctx.currentTime
        if (cfg.mode === 'geiger') {
          tone(slice, { type: 'square', hz: (kind === 'tick' ? 1900 : 1200) * pm, start: t0, attack: 0.003, dur: 0.025, peak: 0.03 * scale })
          return
        }
        if (cfg.mode === 'teletype') {
          tone(slice, { type: 'triangle', hz: (kind === 'tick' ? 1600 : 980) * pm, start: t0, attack: 0.002, dur: 0.022, peak: 0.028 * scale })
          tone(slice, { type: 'sine', hz: 190 * pm, start: t0, attack: 0.003, dur: 0.045, peak: 0.022 * scale })
          return
        }
        if (cfg.mode === 'sonar') {
          const pingHz = sizeAdjustedHz(kind === 'chord' ? 540 : 740, sizeBytes)
          tone(slice, { type: 'sine', hz: pingHz, endHz: pingHz * 0.72, start: t0, attack: 0.015, dur: 0.58, peak: 0.032 * scale })
          tone(slice, { type: 'sine', hz: pingHz * 0.96, start: t0 + 0.19, attack: 0.01, dur: 0.32, peak: 0.012 * scale })
          return
        }
        if (cfg.mode === 'morse') {
          const cwHz = (640 + (Math.abs(slice) % 8) * 35) * pm
          const bits = Math.abs(slice) & 3
          const d1 = bits & 1 ? 0.095 : 0.042
          const d2 = bits & 2 ? 0.095 : 0.042
          tone(slice, { type: 'sine', hz: cwHz, start: t0, attack: 0.004, dur: d1, peak: 0.026 * scale })
          tone(slice, { type: 'sine', hz: cwHz, start: t0 + d1 + 0.032, attack: 0.004, dur: d2, peak: 0.024 * scale })
          return
        }
        if (cfg.mode === 'pulsar') {
          const pulseHz = sizeAdjustedHz(200 + (Math.abs(slice) % 12) * 30, sizeBytes)
          tone(slice, { type: 'triangle', hz: pulseHz, endHz: pulseHz * 0.55, start: t0, attack: 0.004, dur: 0.05, peak: 0.03 * scale })
          tone(slice, { type: 'sine', hz: pulseHz * 1.5, start: t0 + 0.065, attack: 0.004, dur: 0.045, peak: 0.016 * scale })
          return
        }
        const scaleTable = cfg.mode === 'minor' ? MINOR_HZ : SCALE_HZ
        const baseHz = sizeAdjustedHz(scaleTable[Math.abs(slice) % scaleTable.length] ?? 440, sizeBytes)
        const hz = kind === 'chord' ? baseHz * 0.5 : baseHz
        const dur = cfg.mode === 'minor' ? 0.44 : kind === 'chord' ? 0.35 : 0.22
        tone(slice, {
          type: kind === 'chord' || cfg.mode === 'drone' ? 'sine' : 'triangle',
          hz, start: t0, attack: 0.02, dur, peak: (kind === 'chord' ? 0.025 : 0.035) * scale,
        })
        if (cfg.mode === 'minor') {
          tone(slice, { type: 'sine', hz: hz * 2.006, start: t0 + 0.01, attack: 0.025, dur: 0.36, peak: 0.011 * scale })
        }
      } catch { /* audio node limit or closed context */ }
    },
    destroy() {
      on = false
      stopDrone()
      if (ctx) {
        void ctx.close().catch(() => {})
        ctx = null
      }
    },
  }
}
