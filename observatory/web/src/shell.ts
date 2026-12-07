import { h } from './dom'

// mountShell lays out the page skeleton: a "Skip to content" link, then
// (once mountHud inserts it before <main>) the HUD, then <main id="lens">
// holding the current view. Keyboard and screen-reader users meet the site
// navigation first and can jump straight past it.
export function mountShell(app: HTMLElement): { main: HTMLElement } {
  const main = app.querySelector<HTMLElement>('main[data-lab]') ??
    h('main', { id: 'lens', tabindex: -1, 'aria-label': 'Current view' })
  // The URL hash routes views, so the link moves focus itself rather than
  // navigating to #lens.
  const skip = h('a', { class: 'skip-link', href: '#lens' }, 'Skip to content')
  skip.addEventListener('click', e => { e.preventDefault(); main.focus() })
  app.append(skip, main)
  return { main }
}
