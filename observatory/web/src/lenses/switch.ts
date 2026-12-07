import { reportClientError } from '../errors'
import type { Lens } from './types'

export type LensName = 'ring' | 'graph' | 'stats'

// A mounter builds a lens. It may load its code on demand (the graph lens
// and cosmos.gl live in their own chunk). switchTo lets a lens switch lens
// itself, as the graph's WebGL fallback does with "Back to the ring".
export type Mounter = (switchTo: (n: LensName) => void) => Lens | Promise<Lens>

// lensSwitch owns the current lens. Choosing the lens already showing is a
// no-op (no remount, so the ring keeps its eased heights), every change is
// reported through onChange whoever made it, and a lens that finishes
// loading after the user moved on is destroyed straight away.
export function lensSwitch(mounters: Partial<Record<LensName, Mounter>>, onChange: (n: LensName) => void) {
  let current: LensName | undefined
  let lens: Lens | undefined
  let seq = 0
  const switchTo = (name: LensName): Promise<void> => {
    if (name === current) return Promise.resolve()
    const my = ++seq
    current = name
    onChange(name)
    lens?.destroy()
    lens = undefined
    return Promise.resolve()
      .then(() => {
        const mount = mounters[name]
        if (!mount) throw new Error(`no view named ${name}`)
        return mount(n => { void switchTo(n) })
      })
      .then(l => { if (my === seq) lens = l; else l.destroy() })
      .catch((e: unknown) => {
        reportClientError('lens', `${name} view failed to load: ${e instanceof Error ? e.message : String(e)}`)
        // The lens's code failed to load (offline, say): go back to the ring.
        if (my === seq && name !== 'ring') { current = undefined; void switchTo('ring') }
      })
  }
  return { switchTo, current: () => current }
}
