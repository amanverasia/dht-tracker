type Attrs = Record<string, string | number | boolean | EventListener | undefined>

// h builds an element. String children become text nodes, so untrusted text
// can never be parsed as HTML.
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: (Node | string | null | undefined)[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false) continue
    if (typeof v === 'function') el.addEventListener(k.replace(/^on/, ''), v)
    else if (v === true) el.setAttribute(k, '')
    else el.setAttribute(k, String(v))
  }
  for (const c of children) {
    if (c === null || c === undefined) continue
    el.append(typeof c === 'string' ? document.createTextNode(c) : c)
  }
  return el
}

export function clear(el: Element) {
  while (el.firstChild) el.firstChild.remove()
}

// onBackdropClick runs close when a click lands outside the dialog's box.
// A click on the dialog's own padding also has the dialog as its target, so
// the target alone cannot tell the backdrop from the padding.
export function onBackdropClick(dlg: HTMLElement, close: () => void) {
  dlg.addEventListener('click', e => {
    if (e.target !== dlg) return
    const r = dlg.getBoundingClientRect()
    const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom
    if (!inside) close()
  })
}

// placeTip puts a fixed-position tooltip beside (x, y), kept inside the
// viewport: it flips to the other side of the point when it would overflow.
export function placeTip(tip: HTMLElement, x: number, y: number) {
  const gap = 12, edge = 8
  const w = tip.offsetWidth, hgt = tip.offsetHeight
  const vw = window.innerWidth, vh = window.innerHeight
  let left = x + gap, top = y + gap
  if (left + w > vw - edge) left = x - gap - w
  if (top + hgt > vh - edge) top = y - gap - hgt
  tip.style.left = `${Math.max(edge, left)}px`
  tip.style.top = `${Math.max(edge, top)}px`
}
