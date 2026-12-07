// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mountTimelapse } from './timelapse'

afterEach(() => { vi.useRealTimers(); document.body.replaceChildren() })

const times = [1000, 1300, 1600, 1900]
const make = (extra = {}) => {
  const heard: (number | undefined)[] = []
  const t = mountTimelapse({ onAt: a => heard.push(a), debounce: 100, stepMs: 500, ...extra })
  document.body.append(t.el)
  t.setTimes(times, undefined)
  const slider = t.el.querySelector<HTMLInputElement>('input[type=range]')!
  const btn = (act: string) => t.el.querySelector<HTMLButtonElement>(`[data-act=${act}]`)!
  return { t, heard, slider, btn }
}

describe('timelapse', () => {
  it('sits on the latest snapshot, with a slider over all of them', () => {
    const { slider, btn, t } = make()
    expect(slider.max).toBe('3')
    expect(slider.value).toBe('3')
    expect(btn('live').disabled).toBe(true)
    expect(t.el.querySelector('output')!.textContent).toContain('latest')
    expect(slider.getAttribute('aria-valuetext')).toContain('latest')
  })
  it('debounces a drag into one exact snapshot time', () => {
    vi.useFakeTimers()
    const { slider, heard } = make()
    for (const v of ['2', '1', '0']) { slider.value = v; slider.dispatchEvent(new Event('input')) }
    expect(heard).toEqual([])
    vi.advanceTimersByTime(100)
    expect(heard).toEqual([1000])
  })
  it('reports the latest snapshot as undefined, so the page stays live', () => {
    vi.useFakeTimers()
    const { slider, heard, btn } = make()
    slider.value = '0'; slider.dispatchEvent(new Event('input')); vi.advanceTimersByTime(100)
    btn('live').click()
    expect(heard).toEqual([1000, undefined])
    expect(slider.value).toBe('3')
  })
  it('plays from the start through to live, one snapshot per step, then stops', () => {
    vi.useFakeTimers()
    const { slider, heard, btn } = make()
    btn('play').click()
    expect(btn('play').getAttribute('aria-pressed')).toBe('true')
    expect(heard).toEqual([1000])
    vi.advanceTimersByTime(500); vi.advanceTimersByTime(500)
    expect(heard).toEqual([1000, 1300, 1600])
    vi.advanceTimersByTime(500)
    expect(heard).toEqual([1000, 1300, 1600, undefined])
    expect(btn('play').getAttribute('aria-pressed')).toBe('false')
    expect(slider.value).toBe('3')
    vi.advanceTimersByTime(5000)
    expect(heard).toHaveLength(4)
  })
  it('pauses on a second click or a drag, and slows down for reduced motion', () => {
    vi.useFakeTimers()
    const a = make()
    a.btn('play').click()
    a.btn('play').click()
    vi.advanceTimersByTime(5000)
    expect(a.heard).toEqual([1000])
    document.body.replaceChildren()
    const b = make({ reduced: () => true })
    b.btn('play').click()
    vi.advanceTimersByTime(999)
    expect(b.heard).toEqual([1000])
    vi.advanceTimersByTime(1)
    expect(b.heard).toEqual([1000, 1300])
    b.slider.value = '0'; b.slider.dispatchEvent(new Event('input'))
    expect(b.btn('play').getAttribute('aria-pressed')).toBe('false')
  })
  it('follows the URL without announcing, and explains when there is little to scrub', () => {
    const { t, slider, heard } = make()
    t.setAt(1650)
    expect(slider.value).toBe('2')
    expect(heard).toEqual([])
    t.setTimes([1000], undefined)
    expect(t.el.textContent).toContain('needs two snapshots')
    expect(t.el.querySelector<HTMLButtonElement>('[data-act=play]')!.disabled).toBe(true)
  })
  it('is hidden until shown, and cleans up', () => {
    const { t } = make()
    expect(t.el.hidden).toBe(true)
    t.show(true)
    expect(t.el.hidden).toBe(false)
    t.destroy()
    expect(document.body.contains(t.el)).toBe(false)
  })
})
