import { h } from '../dom'
import { parseHash } from '../lenses/route'
import { openPanel } from '../overlay'
import { mountKademliaStepper } from './kademlia'

// The glossary: what each view and figure shows, and the BitTorrent
// Enhancement Proposals (BEPs) behind it. All text is ours.

export interface Entry { id: string; title: string; text: string[]; beps?: number[] }

export const BEP_TITLES: Record<number, string> = {
  5: 'DHT Protocol', 9: 'Extension for Peers to Send Metadata Files', 10: 'Extension Protocol',
  33: 'DHT scrapes', 42: 'DHT Security extension', 51: 'DHT Infohash Indexing',
}

const bepUrl = (n: number) => `https://www.bittorrent.org/beps/bep_${String(n).padStart(4, '0')}.html`

export const VIEWS: Entry[] = [
  { id: 'ring', title: 'The ring (keyspace)', beps: [5], text: [
    'Every node and every torrent has a 160-bit ID. The ring lays that whole ID space out as a clock, 0x00… at the top, clockwise to 0xff…, in 360 slices.',
    'Waves show how much the crawler heard from each slice, blue chords are lookups jumping across the keyspace, and rust ticks mark torrents as they are discovered at their own ID. The Ring tools let you place any infohash on it.'] },
  { id: 'keyspace', title: 'Keyspace and neighbourhood', beps: [5], text: [
    'DHT nodes are responsible for the infohashes closest to their own ID (by XOR distance). So the nodes that matter for a torrent are the ones in the same slice of the ring, and the slices next to it.',
    'Paste an infohash or magnet link into the Ring tools to see its slice, how many alive nodes sit in that neighbourhood, and whether we have its details. This uses only data we already hold: nothing is looked up on the network for you.'] },
  { id: 'lookup', title: 'Lookup replay', beps: [5], text: [
    'A get_peers lookup walks the ring: ask the closest nodes you know, they point to closer ones, repeat. Replay animates a real recent lookup of ours, reduced to ring slices: where it asked, in order, converging on the target.',
    'Only slice numbers are kept (1/360 of the keyspace each), never node IDs or addresses, and only the last few lookups are remembered.'] },
  { id: 'graph', title: 'The graph', text: [
    'Each dot is a node we talked to in the last 10 minutes; a line means one told us about the other. Colour by client or country. Pick a network under “explore a network” for its panel.'] },
  { id: 'map', title: 'Where the network lives', text: [
    'Alive nodes by country, with cities as dots. Locations come from the DB-IP Lite database and are approximate; no address is ever published.'] },
  { id: 'networks', title: 'Network owners (autonomous systems)', text: [
    'Every address belongs to a network run by someone: a home internet provider, a university, a hosting company. Each has an AS number. Click a network in Stats, or pick one in the graph, for its alive-node count, countries, client mix and whether it is a hosting provider.',
    'Only aggregate counts are used, and rows under five nodes are dropped so no single machine stands out.'] },
  { id: 'clients', title: 'Clients and client share', text: [
    'The “v” tag nodes send in their messages names their software (libtorrent, µTorrent, qBittorrent…). It is self-reported, so treat it as best effort. The share chart stacks the biggest clients over the last 48 hours.'] },
  { id: 'daynight', title: 'Follow the sun (day/night)', text: [
    'For the busiest countries, how many nodes are alive at each UTC hour of the day, averaged over the stored window and shaded against that country’s own busiest hour. People switch their computers on in the evening, so the bright band follows the sun.'] },
  { id: 'timelapse', title: 'Timelapse', text: [
    'Every five minutes the crawler stores a snapshot of the network and torrent breakdowns. The scrubber steps through the last 48 hours of them and redraws the snapshot figures (map, countries, networks, clients, categories, sizes, trending words) as they were. Time-series charts keep their own range.'] },
  { id: 'lifecycle', title: 'How long torrents stay active', text: [
    'A torrent’s lifetime here is the time between the first and last time we saw it announced or sampled. Short means it blipped once; long means people keep sharing it. The detail dialog shows one torrent’s timeline, the Torrents tab all categories.'] },
  { id: 'trends', title: 'Category trends and rising words', beps: [51], text: [
    'New torrents per hour by category (complete hours only, adult not charted). Rising words are the words whose share of the trending list grew most since the snapshot about 24 hours earlier; adult and hidden titles are excluded.'] },
  { id: 'treemap', title: 'Size and file types', text: [
    'Bytes of the torrents in the window, by category, split by each torrent’s dominant file type. This is what they would take to download, not what the site stores. Adult is a single tile with no breakdown.'] },
  { id: 'boards', title: 'Leaderboards', beps: [33], text: [
    'Biggest swarms (only torrents whose swarm we actually scraped), the largest newly seen torrents, and the torrents visitors flagged most, as counts and a category only. Adult and hidden torrents are left out of the first two.'] },
  { id: 'politeness', title: 'How polite this node is', beps: [5, 42], text: [
    'We run one node, with one ID, that answers like any other, limits each remote address to a few queries a minute, never contacts private ranges, and drops over-limit inbound queries without replying. “About this node” shows the caps next to what happened.'] },
  { id: 'feeds', title: 'Feeds and the embeddable widget', text: [
    '/feeds/recent.xml (RSS) and /feeds/recent.json (JSON Feed) list the newest torrents, optionally with ?category= and ?q=. Adult and hidden items are never listed. /embed is a small live card for an iframe, and /badge.svg serves a compact live status badge. See API & feeds (#api) for examples.'] },
  { id: 'countries', title: 'Country Explorer', text: [
    'Open #country=DE (or click any country in the Stats map or Protocol compliance table) for alive-node share, hosting vs residential ratio, BEP 51 / BEP 42 compliance, top networks, clients, cities and 24-hour UTC rhythm. Rows under five alive nodes are omitted.'] },
  { id: 'protocol', title: 'Protocol & Ecosystem', text: [
    'Compares client BEP 51 / BEP 42 support, exotic client diversity, hosting vs residential node churn half-lives, XOR distance vs physical latency, and inbound vs outbound KRPC message mix.'] },
  { id: 'referrals', title: 'Cross-border referral flows', text: [
    'Tracks where nodes refer queries across borders and between hosting and home networks. Flows below five referrals are dropped.'] },
  { id: 'archive', title: 'Long-term macro archive', text: [
    'Compact daily rollups of node counts, indexed torrents, bytes and top countries/clients/categories retained for 30, 90 or 365 days after individual 48-hour torrents and raw 5-minute snapshots prune.'] },
]

export const PROTOCOL: Entry[] = [
  { id: 'bep-5', title: 'BEP 5: the DHT', beps: [5], text: ['Nodes find each other and torrents with four queries: ping, find_node, get_peers and announce_peer. Distance between IDs is XOR; each node keeps a routing table of buckets by shared prefix.'] },
  { id: 'bep-9', title: 'BEP 9 and 10: metadata', beps: [9, 10], text: ['A magnet link holds only an infohash. BEP 10 lets two peers agree on extensions and BEP 9 lets one send the other the torrent’s info dictionary in pieces. We fetch it from peers and check it hashes to the infohash (SHA-1) before storing anything.'] },
  { id: 'bep-33', title: 'BEP 33: scrapes', beps: [33], text: ['A get_peers reply can carry two Bloom filters, one of seeders and one of leechers. Their population estimates give a swarm’s size without connecting to anyone. That is where seeders and leechers on this site come from; they are estimates.'] },
  { id: 'bep-42', title: 'BEP 42: node IDs', beps: [42], text: ['A node’s ID should derive from its public IP, which makes it costly to forge many IDs (Sybil attacks). We use a compliant ID, and only count nodes in the statistics whose ID fits their address. That is also why we never publish our own ID.'] },
  { id: 'bep-51', title: 'BEP 51: infohash indexing', beps: [51], text: ['sample_infohashes asks a node for a random sample of the torrents it knows. It is how most torrents on this site are found, instead of waiting for announces.'] },
  { id: 'simulator', title: 'Interactive Kademlia lookup stepper', beps: [5], text: ['Step through how an iterative lookup converges on an 8-bit toy ring (16 nodes) using XOR distance. Runs completely offline in your browser with zero network traffic.'] },
]

function entryNode(e: Entry): HTMLElement {
  const links = (e.beps ?? []).map(n => h('a', { href: bepUrl(n), target: '_blank', rel: 'noopener noreferrer' }, `BEP ${n}`))
  const withCommas: (Node | string)[] = []
  links.forEach((l, i) => { if (i) withCommas.push(', '); withCommas.push(l) })
  return h('section', { id: `learn-${e.id}`, tabindex: -1, class: 'learn-entry' }, h('h3', {}, e.title), ...e.text.map(t => h('p', {}, t)),
    e.id === 'simulator' ? mountKademliaStepper() : null,
    links.length ? h('p', { class: 'label' }, 'Specs: ', ...withCommas) : null)
}

export function content(): Node[] {
  return [
    h('p', {}, 'What each view and figure shows, and the BitTorrent Enhancement Proposals (BEPs) the crawler speaks. Questions about the site itself are in ', h('a', { href: '#about' }, 'About'), '.'),
    h('h3', { class: 'learn-group' }, 'Reading the site'), ...VIEWS.map(entryNode),
    h('h3', { class: 'learn-group' }, 'The protocol'), ...PROTOCOL.map(entryNode),
    h('section', {}, h('h3', {}, 'All specs'), h('ul', {}, ...Object.entries(BEP_TITLES).map(([n, t]) => h('li', {}, h('a', { href: bepUrl(Number(n)), target: '_blank', rel: 'noopener noreferrer' }, `BEP ${n}`), `: ${t}`)))),
  ]
}

// show opens the glossary, at a topic when the link names one.
export function show(topic: string | undefined, hooks: { onClose: () => void }) {
  const panel = openPanel({ id: 'learn', title: 'Learn: what you are looking at', isOwn: hash => parseHash(hash).overlay?.kind === 'learn', onClose: hooks.onClose })
  panel.body.replaceChildren(...content())
  const target = topic ? panel.body.querySelector<HTMLElement>(`#learn-${CSS.escape(topic)}`) : null
  if (target) {
    target.classList.add('learn-target')
    target.scrollIntoView({ block: 'start' })
    target.focus({ preventScroll: true })
  }
}
