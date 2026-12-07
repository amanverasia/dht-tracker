import { h } from './dom'

// helpLink is the small "?" next to a view or figure: a plain link to the
// glossary at one topic (#learn/<topic>), so it works with the keyboard, needs
// no script to follow and can be copied. The glossary itself loads on demand.
export function helpLink(topic: string, what: string): HTMLAnchorElement {
  return h('a', { class: 'help', href: `#learn/${topic}`, 'aria-label': `Learn more: ${what}`, title: `What is this? ${what}` }, '?')
}
