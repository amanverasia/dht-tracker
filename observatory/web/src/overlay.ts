import { h, onBackdropClick } from './dom'

// A panel is a modal dialog over whichever view is open, like About: the node
// page, the glossary and a network owner's panel use it. The URL names the
// open panel (#node, #learn/<topic>, #as=<network>); leaving that hash by
// navigation (Back, a link) closes it, so it never sits over a place the URL
// has moved on from. Only one is open at a time.

export interface PanelOpts {
  // id names the dialog's heading for aria-labelledby.
  id: string
  title: string
  // isOwn reports whether a URL hash is still this panel's.
  isOwn: (hash: string) => boolean
  onClose?: () => void
}

export interface Panel {
  dialog: HTMLDialogElement
  body: HTMLElement
  setTitle(t: string): void
  close(): void
}

let open: Panel | null = null

export function openPanel(opts: PanelOpts): Panel {
  open?.close()
  const closeBtn = h('button', { class: 'close', 'aria-label': 'Close' }, '✕')
  const title = h('h2', { id: `${opts.id}-title`, tabindex: -1 }, opts.title)
  const body = h('div', { class: 'panel-body' })
  const dlg = h('dialog', { class: 'about', 'aria-labelledby': `${opts.id}-title` }, h('div', { class: 'about-head' }, title, closeBtn), body)
  const nativeClose = typeof dlg.close === 'function' ? dlg.close.bind(dlg) : undefined
  const onNavigate = () => { if (!opts.isOwn(location.hash)) panel.close() }
  const panel: Panel = {
    dialog: dlg, body,
    setTitle(t) { title.textContent = t },
    close() {
      if (!dlg.isConnected) return
      if (nativeClose && dlg.open) { try { nativeClose() } catch { /* not modal */ } }
      dlg.remove()
      if (open === panel) open = null
      window.removeEventListener('hashchange', onNavigate)
      window.removeEventListener('popstate', onNavigate)
      opts.onClose?.()
    },
  }
  window.addEventListener('hashchange', onNavigate)
  window.addEventListener('popstate', onNavigate)
  closeBtn.addEventListener('click', () => panel.close())
  dlg.addEventListener('cancel', e => { e.preventDefault(); panel.close() }) // Esc
  onBackdropClick(dlg, () => panel.close())
  document.body.append(dlg)
  if (typeof dlg.showModal === 'function') { try { dlg.showModal() } catch { dlg.setAttribute('open', '') } } else dlg.setAttribute('open', '')
  title.focus({ preventScroll: true })
  open = panel
  return panel
}

// meter is a labelled bar: how much of a limit is used. It is a real
// <meter>, so assistive technology reads the value, with the numbers beside it as text.
export function meter(label: string, value: number, max: number, text: string): HTMLElement {
  const m = h('meter', { min: 0, max: Math.max(1, max), value: Math.min(Math.max(0, value), Math.max(1, max)), 'aria-label': label })
  return h('div', { class: 'meter-row' }, h('span', { class: 'label' }, label), m, h('span', { class: 'num' }, text))
}
