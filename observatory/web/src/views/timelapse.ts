import { h } from '../dom'
import { ago } from '../format'
import { helpLink } from '../help'

// The Stats timelapse: a slider over the stored snapshots (one every five
// minutes for the last 48 hours) with play and pause. Moving it redraws the
// snapshot figures as they were. It only asks for snapshots by their exact
// stored times, never for a time of its own.

export interface Timelapse {
  el: HTMLElement
  // setTimes gives the stored snapshot times (oldest first); at is the time
  // being shown, or undefined for the latest.
  setTimes(times: number[], at: number | undefined): void
  // setAt moves the slider without telling anyone (the URL changed).
  setAt(at: number | undefined): void
  show(visible: boolean): void
  destroy(): void
}

export interface Opts {
  // onAt hears the chosen time; undefined means the latest snapshot (live).
  onAt: (at: number | undefined) => void
  reduced?: () => boolean
  // debounce is how long dragging waits before a figure redraw; stepMs is the
  // pause between frames while playing (twice that with reduced motion).
  debounce?: number
  stepMs?: number
}

const when = (t: number) => new Date(t * 1000).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })

export function mountTimelapse(opts: Opts): Timelapse {
  const debounce = opts.debounce ?? 220
  const step = opts.stepMs ?? 1100
  let times: number[] = []
  let idx = 0
  let playing = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let tick: ReturnType<typeof setTimeout> | undefined

  const play = h('button', { type: 'button', 'aria-pressed': 'false', 'data-act': 'play' }, '▶ play')
  const slider = h('input', { type: 'range', min: 0, max: 0, step: 1, value: 0, 'aria-label': 'Snapshot time, oldest to newest' })
  const label = h('output', { class: 'num', 'aria-live': 'off' })
  const live = h('button', { type: 'button', 'data-act': 'live' }, 'latest')
  const note = h('span', { class: 'label' })
  const el = h('div', { class: 'timelapse', role: 'group', 'aria-label': 'Timelapse of the snapshot figures', hidden: true },
    play, slider, label, live, note, helpLink('timelapse', 'the timelapse'))

  const last = () => times.length - 1
  const atOf = (i: number) => (i >= last() ? undefined : times[i])
  const text = () => {
    const t = times[idx]
    if (t === undefined) return ''
    return idx >= last() ? `latest · ${when(t)}` : `${when(t)} · ${ago(t)}`
  }
  const paint = () => {
    slider.max = String(Math.max(0, last()))
    slider.value = String(idx)
    const t = text()
    label.textContent = t
    slider.setAttribute('aria-valuetext', t)
    live.disabled = idx >= last()
    play.textContent = playing ? '❚❚ pause' : '▶ play'
    play.setAttribute('aria-pressed', String(playing))
    const enough = times.length >= 2
    slider.disabled = play.disabled = !enough
    note.textContent = enough ? '' : 'needs two snapshots; one is saved every 5 minutes'
  }
  const stop = () => { playing = false; clearTimeout(tick); paint() }
  const emit = () => opts.onAt(atOf(idx))

  slider.addEventListener('input', () => {
    if (playing) stop()
    idx = Number(slider.value)
    paint()
    clearTimeout(timer)
    timer = setTimeout(emit, debounce)
  })
  live.addEventListener('click', () => { stop(); clearTimeout(timer); idx = last(); paint(); emit() })
  const advance = () => {
    if (!playing) return
    if (idx >= last()) { stop(); return }
    idx++
    paint()
    emit()
    if (idx >= last()) { stop(); return }
    tick = setTimeout(advance, opts.reduced?.() ? step * 2 : step)
  }
  play.addEventListener('click', () => {
    if (playing) { stop(); return }
    if (times.length < 2) return
    clearTimeout(timer)
    if (idx >= last()) idx = 0
    playing = true
    paint()
    emit()
    tick = setTimeout(advance, opts.reduced?.() ? step * 2 : step)
  })

  const indexOf = (at: number | undefined) => {
    if (at === undefined || !times.length) return last()
    let lo = 0
    for (let i = 0; i < times.length; i++) if ((times[i] ?? 0) <= at) lo = i
    return lo
  }
  return {
    el,
    setTimes(t, at) {
      times = t
      idx = Math.max(0, indexOf(at))
      paint()
    },
    setAt(at) { if (playing) stop(); idx = Math.max(0, indexOf(at)); paint() },
    show(v) { el.hidden = !v },
    destroy() { clearTimeout(timer); clearTimeout(tick); playing = false; el.remove() },
  }
}
