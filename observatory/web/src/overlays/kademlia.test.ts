// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mountKademliaStepper } from './kademlia'

afterEach(() => { vi.useRealTimers(); document.body.replaceChildren() })

describe('Kademlia interactive stepper', () => {
  it('steps locally with zero fetch calls and converges to target', () => {
    const fetchSpy = vi.fn()
    vi.stubGlobal('fetch', fetchSpy)
    const root = mountKademliaStepper()
    document.body.append(root)
    const stepBtn = [...root.querySelectorAll('button')].find(b => b.textContent === 'Step')!
    const status = root.querySelector('.sim-status')!
    expect(status.textContent).toContain('Step 0')
    for (let i = 0; i < 12 && !stepBtn.disabled; i++) stepBtn.click()
    expect(status.textContent).toContain('Converged')
    expect(root.querySelectorAll('.sim-log li').length).toBeGreaterThan(1)
    expect(fetchSpy).not.toHaveBeenCalled()
    vi.unstubAllGlobals()
  })

  it('plays and pauses cleanly and resets state', () => {
    vi.useFakeTimers()
    const root = mountKademliaStepper()
    document.body.append(root)
    const playBtn = [...root.querySelectorAll('button')].find(b => b.textContent === 'Play')!
    const resetBtn = [...root.querySelectorAll('button')].find(b => b.textContent === 'Reset')!
    playBtn.click()
    expect(playBtn.textContent).toBe('Pause')
    vi.advanceTimersByTime(1000)
    expect(root.querySelectorAll('.sim-log li').length).toBeGreaterThan(1)
    resetBtn.click()
    expect(root.querySelectorAll('.sim-log li').length).toBe(1)
    expect(playBtn.textContent).toBe('Play')
  })
})
