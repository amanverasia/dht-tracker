import { h } from './dom'

// siteLinks are the site's own pages that sit outside the three views: the
// politeness page, API explorer, the glossary and the RSS feed of recent torrents.
export function siteLinks(): (Node | string)[] {
  return [
    h('a', { href: '#node' }, 'About this node'), ' · ',
    h('a', { href: '#api' }, 'API & feeds'), ' · ',
    h('a', { href: '#learn' }, 'Learn'), ' · ',
    h('a', { href: '#almanac' }, 'Broadsheet'), ' · ',
    h('a', { href: '#wire' }, 'Wire'), ' · ',
    h('a', { href: '#compare=DE,US' }, 'Compare'), ' · ',
    h('a', { href: '#tour' }, 'Tour'), ' · ',
    h('a', { href: '/feeds/recent.xml', target: '_blank', rel: 'noopener', title: 'RSS feed of the newest torrents (adult titles excluded)' }, 'RSS'),
  ]
}

export const countryLink = (code: string, label?: string): HTMLElement =>
  h('a', { href: `#country=${code.toUpperCase()}`, class: 'entity-link' }, label || code.toUpperCase())

export const apiLink = (label = 'API & feeds'): HTMLElement =>
  h('a', { href: '#api' }, label)
