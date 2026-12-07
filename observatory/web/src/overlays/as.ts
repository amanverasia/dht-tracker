import { getASNs } from '../api'
import { rankRows } from '../charts/rank'
import { h } from '../dom'
import { ago, count, pct } from '../format'
import { helpLink } from '../help'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import type { ASInfo, Bucket } from '../types'

// breakdown lists a mix (countries, clients) as ranked rows with bars. Labels
// are server text and only become text nodes.
function breakdown(title: string, buckets: Bucket[], total: number): HTMLElement {
  const rows = rankRows(buckets, 8)
  if (!rows.length) return h('section', {}, h('h3', {}, title), h('p', { class: 'label' }, 'too few nodes to list without singling any out'))
  return h('section', {}, h('h3', {}, title), h('div', { class: 'rank' }, ...rows.flatMap(r => [
    h('span', {}, r.label), h('span', { class: 'num' }, `${count(r.count)} · ${pct(r.count / Math.max(1, total))}`),
    h('div', { class: 'bar' }, h('span', { style: `width:${(r.share * 100).toFixed(1)}%` })),
  ])))
}

// findNetwork matches a panel link to a network: by AS number (from the
// Stats bars) or by organisation name (from the graph, whose nodes carry only that).
export function findNetwork(asns: ASInfo[], id: string): ASInfo | undefined {
  const want = id.trim().toLowerCase()
  return asns.find(a => a.key.toLowerCase() === want) ?? asns.find(a => a.org.trim().toLowerCase() === want)
}

// show opens the network-owner panel: one network's alive nodes, hosting flag,
// countries and client mix, from aggregate counts only (never a single node).
export function show(id: string, hooks: { onClose: () => void }) {
  const panel = openPanel({ id: 'as', title: 'Network owner', isOwn: hash => parseHash(hash).overlay?.kind === 'as', onClose: hooks.onClose })
  panel.body.replaceChildren(h('p', { role: 'status' }, 'Loading…'))
  panel.dialog.setAttribute('aria-busy', 'true')
  getASNs().then(res => {
    if (!panel.dialog.isConnected) return
    const a = findNetwork(res.asns, id)
    if (!a) {
      panel.body.replaceChildren(
        h('p', {}, `No details for “${id}”. Only the busiest ${res.asns.length || 50} networks are described, and they appear after the first snapshot (a minute or so after the crawler starts).`),
        h('p', {}, h('a', { href: '#stats' }, 'Back to the Stats view')))
      return
    }
    panel.setTitle(a.org || a.key)
    const known = Math.max(1, res.total)
    panel.body.replaceChildren(
      h('p', { class: 'label' }, `${a.key} · alive nodes in the last 15 minutes · snapshot ${res.at ? ago(res.at) : 'pending'}`),
      h('p', {}, h('b', { class: 'num' }, count(a.count)), ` alive nodes, ${pct(a.count / known)} of those with a known network.`),
      h('p', {}, a.hosting
        ? 'A hosting or cloud network: most nodes here are servers, seedboxes or VPN exits rather than home connections.'
        : 'Not recognised as a hosting network: most likely an internet provider, so these are mostly home and office connections.'),
      breakdown('Countries', a.countries, a.count),
      breakdown('Client software', a.clients, a.count),
      h('p', { class: 'label' }, 'Counts of alive nodes only; rows with fewer than five nodes are left out so no single machine can be singled out. ', helpLink('networks', 'network owners')),
      h('p', {}, h('a', { href: '#stats' }, 'All networks in Stats'), ' · ', h('a', { href: `#compare=${encodeURIComponent(a.key)},${a.key === 'AS24940' ? 'AS16509' : 'AS24940'}` }, `Compare ${a.key} with…`)))
  }).catch(() => {
    if (panel.dialog.isConnected) panel.body.replaceChildren(h('p', {}, 'Could not load network details. Try again in a moment.'))
  }).finally(() => panel.dialog.removeAttribute('aria-busy'))
}
