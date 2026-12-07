import type { Overlay } from '../lenses/route'
import type { Store } from '../store'

// openOverlay shows an overlay from its URL. Each overlay's code loads on
// demand, so none of it is in the first-load chunk.
export async function openOverlay(o: Overlay, hooks: { onClose: () => void; store?: Store }): Promise<void> {
  if (o.kind === 'node') (await import('./node')).show(undefined, hooks)
  else if (o.kind === 'api') (await import('./api')).show(hooks)
  else if (o.kind === 'learn') (await import('./learn')).show(o.topic, hooks)
  else if (o.kind === 'country') (await import('./country')).show(o.code, hooks)
  else if (o.kind === 'settings') (await import('./settings')).show(o.tab, hooks)
  else if (o.kind === 'terminal') (await import('./terminal')).show(o.cmd, hooks)
  else if (o.kind === 'wire') (await import('./wire')).show(hooks)
  else if (o.kind === 'almanac') (await import('./almanac')).show(hooks)
  else if (o.kind === 'compare') (await import('./compare')).show(o.a, o.b, hooks)
  else if (o.kind === 'tour') (await import('./tours')).show(o.id, hooks)
  else (await import('./as')).show(o.id, hooks)
}
