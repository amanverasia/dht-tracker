import { h } from './dom'

// The one credit line shared by every esdy.cc tool: who made it, and where to
// find the rest. Used in the HUD footer, the Stats view and the About overlay.
export const CREDIT = {
  name: 'Aman Verasia',
  creator: { href: 'https://amanverasia.com/', text: 'Aman Verasia' },
  site: { href: 'https://estudely.com', text: 'An Estudely tool' },
  tools: { href: 'https://estudely.com/tools/', text: 'All tools' },
  about: { href: 'https://estudely.com/about/', text: 'About Estudely' },
  github: { href: 'https://github.com/amanverasia/dht-tracker', text: 'GitHub' },
}

const link = (l: { href: string; text: string }) => h('a', { href: l.href, target: '_blank', rel: 'noopener noreferrer' }, l.text)

export function creditNodes(): (Node | string)[] {
  return [
    h('span', {}, 'made by ', link(CREDIT.creator), ' · ', link(CREDIT.github)),
    h('nav', { class: 'estudely-links', 'aria-label': 'Estudely' },
      link(CREDIT.site), link(CREDIT.tools), link(CREDIT.about)),
  ]
}
