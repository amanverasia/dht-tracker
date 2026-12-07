// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SoundMode } from '../settings'
import { createSoundscape } from './sound'

afterEach(() => { vi.unstubAllGlobals() })

describe('DHT soundscape', () => {
  it('stays muted until toggled on and closes cleanly on destroy', () => {
    const close = vi.fn(async () => {})
    const start = vi.fn()
    const stop = vi.fn()
    const AudioCtx = vi.fn(function AudioCtx(this: Record<string, unknown>) {
      this.state = 'running'
      this.currentTime = 0
      this.destination = {}
      this.close = close
      this.createOscillator = () => ({
        type: 'sine',
        frequency: { setValueAtTime: vi.fn() },
        connect: vi.fn(),
        start,
        stop,
      })
      this.createGain = () => ({
        gain: { setValueAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() },
        connect: vi.fn(),
      })
    })
    vi.stubGlobal('AudioContext', AudioCtx)

    const s = createSoundscape()
    expect(s.isOn()).toBe(false)
    expect(AudioCtx).not.toHaveBeenCalled()
    s.playSlice(10, 'tick')
    expect(AudioCtx).not.toHaveBeenCalled()

    expect(s.toggle()).toBe(true)
    expect(s.isOn()).toBe(true)
    expect(AudioCtx).toHaveBeenCalledTimes(1)
    s.playSlice(10, 'tick')
    expect(start).toHaveBeenCalledTimes(1)
    expect(stop).toHaveBeenCalledTimes(1)

    expect(s.toggle()).toBe(false)
    expect(s.isOn()).toBe(false)
    s.destroy()
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('supports geiger ticks, harmonic drone, and stereo panner configuration', () => {
    const panSet = vi.fn()
    const oscStart = vi.fn()
    const oscStop = vi.fn()
    const AudioCtx = vi.fn(function AudioCtx(this: Record<string, unknown>) {
      this.state = 'running'
      this.currentTime = 1
      this.destination = {}
      this.close = vi.fn(async () => {})
      this.createStereoPanner = () => ({ pan: { setValueAtTime: panSet }, connect: vi.fn() })
      this.createOscillator = () => ({ type: 'sine', frequency: { setValueAtTime: vi.fn() }, connect: vi.fn(), start: oscStart, stop: oscStop })
      this.createGain = () => ({ gain: { setValueAtTime: vi.fn(), setTargetAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() }, connect: vi.fn() })
    })
    vi.stubGlobal('AudioContext', AudioCtx)

    const s = createSoundscape({ mode: 'geiger', stereo: true, volume: 0.8 })
    s.setEnabled(true)
    s.playSlice(90, 'tick', 10_000_000_000)
    expect(panSet).toHaveBeenCalled()
    expect(oscStart).toHaveBeenCalled()

    s.configure({ mode: 'drone', volume: 0.5 })
    expect(oscStart).toHaveBeenCalledTimes(3) // 1 geiger + 2 drone oscillators
    s.destroy()
    expect(oscStop).toHaveBeenCalled()
  })

  it('supports all 8 instrument voices, event filtering, pitch scaling, density throttling, and force preview', () => {
    const startFreqs: number[] = []
    let oscStarts = 0
    const AudioCtx = vi.fn(function AudioCtx(this: Record<string, unknown>) {
      this.state = 'running'
      this.currentTime = 2
      this.destination = {}
      this.close = vi.fn(async () => {})
      this.createStereoPanner = () => ({ pan: { setValueAtTime: vi.fn() }, connect: vi.fn() })
      this.createOscillator = () => ({
        type: 'sine',
        frequency: {
          setValueAtTime: (hz: number) => { startFreqs.push(hz) },
          exponentialRampToValueAtTime: vi.fn(),
        },
        connect: vi.fn(),
        start: () => { oscStarts++ },
        stop: vi.fn(),
      })
      this.createGain = () => ({
        gain: { setValueAtTime: vi.fn(), setTargetAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() },
        connect: vi.fn(),
      })
    })
    vi.stubGlobal('AudioContext', AudioCtx)

    const modes: SoundMode[] = ['pentatonic', 'minor', 'geiger', 'drone', 'sonar', 'morse', 'pulsar', 'teletype']
    const s = createSoundscape({ stereo: true, volume: 0.6, density: 'balanced', pitch: 'mid', events: 'all' })
    expect(s.setEnabled(true)).toBe(true)

    for (const mode of modes) {
      s.configure({ mode })
      const before = oscStarts
      s.playSlice(123, 'tick', 2_000_000_000, true)
      expect(oscStarts, mode).toBeGreaterThan(before)
    }

    // Events filter skips mismatched kinds unless forced.
    s.configure({ mode: 'pentatonic', events: 'chords' })
    const beforeFilter = oscStarts
    s.playSlice(10, 'tick')
    expect(oscStarts).toBe(beforeFilter)
    s.playSlice(10, 'chord', undefined, true)
    expect(oscStarts).toBe(beforeFilter + 1)
    s.playSlice(10, 'tick', undefined, true)
    expect(oscStarts).toBe(beforeFilter + 2)

    // Pitch register scales output frequency (low = 0.5x vs mid = 1x).
    startFreqs.length = 0
    s.configure({ mode: 'sonar', pitch: 'mid', events: 'all' })
    s.playSlice(0, 'tick', undefined, true)
    const midHz = startFreqs[0] ?? 0
    startFreqs.length = 0
    s.configure({ mode: 'sonar', pitch: 'low' })
    s.playSlice(0, 'tick', undefined, true)
    const lowHz = startFreqs[0] ?? 0
    expect(lowHz).toBeCloseTo(midHz * 0.5, 2)

    // Calm density throttles rapid ticks cleanly.
    s.configure({ mode: 'pentatonic', density: 'calm', pitch: 'mid' })
    const nowSpy = vi.spyOn(performance, 'now')
    nowSpy.mockReturnValue(10_000)
    const b1 = oscStarts
    s.playSlice(1, 'tick')
    expect(oscStarts).toBe(b1 + 1)
    nowSpy.mockReturnValue(10_180) // > 150ms balanced gap, but < 330ms calm gap
    s.playSlice(2, 'tick')
    expect(oscStarts).toBe(b1 + 1)
    nowSpy.mockReturnValue(10_400)
    s.playSlice(3, 'tick')
    expect(oscStarts).toBe(b1 + 2)
    s.destroy()
  })
})
