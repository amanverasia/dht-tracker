import { describe, expect, it, vi } from 'vitest'
import { lensSwitch, type Mounter } from './switch'

const fake = () => {
  const destroy = vi.fn()
  const mount = vi.fn<Mounter>(() => ({ destroy }))
  return { mount, destroy }
}

describe('lensSwitch', () => {
  it('does not remount the lens already showing', async () => {
    const ring = fake(), graph = fake()
    const sw = lensSwitch({ ring: ring.mount, graph: graph.mount }, () => {})
    await sw.switchTo('ring')
    await sw.switchTo('ring')
    expect(ring.mount).toHaveBeenCalledTimes(1)
    expect(ring.destroy).not.toHaveBeenCalled()
  })
  it('reports changes made by a lens itself', async () => {
    const ring = fake()
    let back: ((n: 'ring' | 'graph') => void) | undefined
    const graph: Mounter = s => { back = s; return { destroy: () => {} } }
    const seen: string[] = []
    const sw = lensSwitch({ ring: ring.mount, graph }, n => seen.push(n))
    await sw.switchTo('graph')
    back!('ring') // the fallback's "Back to the ring"
    await vi.waitFor(() => expect(ring.mount).toHaveBeenCalled())
    expect(seen).toEqual(['graph', 'ring'])
    expect(sw.current()).toBe('ring')
  })
  it('drops a lens that finished loading after the user moved on', async () => {
    const ring = fake()
    const gDestroy = vi.fn()
    let resolve!: (l: { destroy(): void }) => void
    const graph: Mounter = () => new Promise(r => { resolve = r })
    const sw = lensSwitch({ ring: ring.mount, graph }, () => {})
    const g = sw.switchTo('graph')
    await sw.switchTo('ring')
    resolve({ destroy: gDestroy })
    await g
    expect(gDestroy).toHaveBeenCalled()
    expect(ring.destroy).not.toHaveBeenCalled()
  })
  it('falls back to the ring when a lens fails to load', async () => {
    const ring = fake()
    const sw = lensSwitch({ ring: ring.mount, graph: () => Promise.reject(new Error('chunk')) }, () => {})
    await sw.switchTo('graph')
    await vi.waitFor(() => expect(ring.mount).toHaveBeenCalled())
    expect(sw.current()).toBe('ring')
  })
})
