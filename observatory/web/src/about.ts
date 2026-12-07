import { h, onBackdropClick } from './dom'
import { creditNodes } from './credit'
import { isAboutHash } from './lenses/route'

// The About overlay explains the site to someone who has never heard of a
// DHT. It opens from the top bar's "? About" button, from the first-visit
// hint, and from dht-tracker.esdy.cc/#about. All text is ours (no untrusted input).

const JOIN = 'https://estudely.com/join-us'

const p = (...parts: (string | Node)[]) => h('p', {}, ...parts)
const ext = (href: string, text: string) => h('a', { href, target: '_blank', rel: 'noopener noreferrer' }, text)
const section = (title: string, ...body: Node[]) => h('section', {}, h('h3', {}, title), ...body)
const faq = (q: string, ...a: (string | Node)[]) => h('details', {}, h('summary', {}, q), ...a.map(x => (typeof x === 'string' ? p(x) : x)))
const term = (word: string, def: string) => [h('dt', {}, word), h('dd', {}, def)]
const key = (k: string, what: string) => [h('dt', {}, h('kbd', {}, k)), h('dd', {}, what)]

function content(): Node[] {
  return [
    section('What is this?',
      p('A live window into the ', h('b', {}, 'BitTorrent DHT'), ': the decentralised “phone book” that torrent apps use to find each other without any central server. Millions of computers around the world each keep a small slice of it.'),
      p('Our crawler joins that network as one ordinary participant. It listens, asks other computers what they know, and shows you what it sees: who is out there, how they are spread across the world, and which torrents are being passed around right now.')),
    section('Reading the Ring',
      p('Every computer in the DHT has a random 160-bit ID, and every torrent has one too (its ', h('i', {}, 'infohash'), '). The circle is that whole ID space laid out like a clock: ', h('code', {}, '0x00…'), ' at the top, running clockwise to ', h('code', {}, '0xff…'), '.'),
      h('ul', {},
        h('li', {}, h('b', {}, 'Waves'), ' rising from the circle show how much activity the crawler sees in each slice of the ID space, second by second.'),
        h('li', {}, h('b', {}, 'Blue lines'), ' across the middle are lookups: one computer pointing us to another somewhere else on the ring.'),
        h('li', {}, h('b', {}, 'Rust ticks'), ' pointing inward are torrents we just discovered, placed at their own ID.')),
      p('Hover the ring to see which slice of the ID space you are pointing at. Open ', h('b', {}, 'Ring tools'), ' to paste an infohash or magnet link and see where it sits, replay a recent lookup, or save the ring as an image. ', h('a', { href: '#learn/ring' }, 'What is this?'))),
    section('Reading the Graph',
      p('Each dot is a computer we talked to in the last 10 minutes. A line means “this one told us about that one”, so you are watching the crawler spread through the network. Colour shows the BitTorrent app a computer runs, or its country (switch with the button at the top). It needs a live connection and a browser with WebGL.')),
    section('The panels',
      h('ul', {},
        h('li', {}, h('b', {}, 'Right now'), ': computers active in the last 15 minutes, torrents in the 48-hour window, how many questions we send per second, and the total size of everything indexed.'),
        h('li', {}, h('b', {}, 'Discovery funnel'), ': torrent IDs found, then how many we managed to fetch details for, and how many failed.'),
        h('li', {}, h('b', {}, 'The network'), ': where computers are (countries), whose networks carry them (internet providers and hosting companies), and which apps they run.'),
        h('li', {}, h('b', {}, 'Last 2 minutes'), ': the crawl’s pulse.'),
        h('li', {}, h('b', {}, 'Torrents flowing through'), ': the newest torrents we found. Click one for its size, files and swarm. The list holds still while your pointer is over it or a row has focus, and can be paused; new arrivals wait behind a “new ↑” button.')),
      p('On a phone, these panels live behind the buttons along the bottom.')),
    section('The Stats view',
      p(h('b', {}, '▤ Stats'), ' has the full charts: the network (growth, geography, providers, apps, response times), the torrents (what kinds, file types, sizes, popularity, how long they stay active), trends (new torrents per hour, rising words, client share, day and night), leaderboards (biggest swarms and newest big torrents) and the crawler itself (traffic and the health of the machine running it). Pick a time range from the last hour to the last 48 hours.'),
      p('On the Network and Torrents tabs, the ', h('b', {}, 'timelapse'), ' slider replays the last 48 hours of five-minute snapshots: drag it, or press play, to see the map, networks, clients and categories as they were. Select a network in the “Who carries it” chart to see its countries and clients.'),
      p('Dashed “restart” lines mark moments the crawler restarted, for example after an update. It keeps its list of computers in memory, so counts start over from there; the torrent data is kept.')),
    section('Under the hood',
      p(h('a', { href: '#node' }, 'About this node'), ' shows how politely this crawler behaves: its caps, its routing table, and what it refused or dropped. ',
        h('a', { href: '#api' }, 'API & feeds'), ' lists public endpoints, badge embeds, and ', h('code', {}, 'curl'), ' terminal routes (try ', h('code', {}, 'curl https://dht-tracker.esdy.cc'), ' or open the ', h('a', { href: '#terminal' }, 'Observatory terminal'), '). ',
        h('a', { href: '#settings' }, 'Settings'), ' customises themes, fonts, overlays, stereo audio, and time formats; ',
        h('a', { href: '#wire' }, 'KRPC Wire'), ' streams anonymised protocol frames; ',
        h('a', { href: '#almanac' }, 'DHT Broadsheet'), ' renders a printable one-page edition; ',
        h('a', { href: '#compare=DE,US' }, 'Compare'), ' pairs countries or ISPs head-to-head; ',
        h('a', { href: '#tour' }, 'Guided tours'), ' walks through the live views; and the ',
        h('a', { href: '#learn' }, 'glossary'), ' explains every view and figure (including the interactive ',
        h('a', { href: '#learn/simulator' }, 'Kademlia simulator'), '), with links to the BitTorrent specifications (BEPs 5, 9, 10, 33, 42 and 51).')),
    section('Feeds and widgets',
      p('The newest torrents (adult and hidden titles left out) are also available as ', ext('/feeds/recent.xml', 'RSS'), ' and ', ext('/feeds/recent.json', 'JSON Feed'), ', optionally narrowed with ', h('code', {}, '?category=video'), ' or ', h('code', {}, '?q=ubuntu'), '. Live SVG badges are served at ', h('code', {}, '/badge.svg'), ' (see ', h('a', { href: '#api' }, 'API & feeds'), ').'),
      p('To show a live card with a mini ring on your own page, embed it in an iframe (add ', h('code', {}, '?theme=dark'), ' or ', h('code', {}, '?theme=light'), ' to force a theme):'),
      h('pre', { class: 'snippet' }, h('code', {}, '<iframe src="https://dht-tracker.esdy.cc/embed" title="Estudely DHT Tracker" width="320" height="260" style="border:0" loading="lazy"></iframe>'))),
    section('Keyboard shortcuts',
      h('dl', { class: 'keys' },
        ...key('⌘K / Ctrl+K', 'Open the quick command palette.'),
        ...key('/', 'Search names, file paths, or infohash prefixes from the last 48 hours.'),
        ...key('r', 'The Ring.'),
        ...key('g', 'The Graph.'),
        ...key('s', 'The Stats view.'),
        ...key('f', 'Toggle full-bleed kiosk mode on the Ring or Graph.'),
        ...key('t', 'Cycle theme mode: system, light paper, dark midnight.'),
        ...key(',', 'Open Settings (themes, overlays, sound, time).'),
        ...key('`', 'Open the built-in Observatory terminal.'),
        ...key('p', 'Pause or resume the torrent feed.'),
        ...key('?', 'This page.')),
      p('They do nothing while you type in a field.')),
    section('What we collect, and what we don’t',
      p('We only collect public torrent ', h('i', {}, 'details'), ': the name, size and file list that BitTorrent apps share with each other before a download starts. We never download or host the files themselves. Torrents leave the index after 48 hours without being seen again. Reported torrent details are kept privately for review for about nine days after the last report.')),
    section('Privacy and safety',
      h('ul', {},
        h('li', {}, 'This page loads everything, fonts included, from this site, with one exception: Cloudflare Web Analytics counts page views. It sets no cookies and does not track you across sites. No other analytics, trackers or third-party font services see your visit.'),
        h('li', {}, 'The server keeps a short access log for security and abuse handling. For each request it records the time, your IP address, your browser’s user-agent string, your country (from Cloudflare), the referring site, and which part of the site was asked for (such as “search” or “torrent details”), but never your search words, torrent hashes or anything you type. The log stays on the server, is never published or shared, and is deleted after 7 days. The server also counts visits in aggregate (page views, daily unique visitors, countries and referring sites); those counts hold no addresses.'),
        h('li', {}, 'No IP addresses are ever published. Computers appear only as a short label (scrambled with a secret key, so it reveals nothing about the address), a country, a network provider and an app name.'),
        h('li', {}, 'Titles of adult content are hidden and show as “Adult content”. Detection uses heuristic word and pattern lists (English, Chinese, Japanese, Korean and Russian terms, and release codes) on the name and up to 1,000 file paths, so it can miss some.'),
        h('li', {}, 'The site is designed to drop torrents whose name or files point to child abuse material, so they are not stored or shown. That check also relies on word and pattern lists and can miss some; please report any you see, and the operator can drop it within a minute.')),
      p('Spotted something that should be hidden? Open the torrent and use ', h('b', {}, 'Report this torrent'), ' at the bottom of its details: it sends only the torrent’s infohash and the reason. The server saves the torrent details for operator review; the report itself stores nothing about you. Like any request, the submission appears in the 7-day access log with your IP address, but the log does not record which torrent you reported. Once reviewed, the operator can hide or drop it within a minute.')),
    section('Questions',
      faq('Can I find my own computer on here?', 'No, by design. We never show addresses, only countries and network providers, so no visitor can be picked out.'),
      faq('Why do most torrents end up “failed”?', 'Most torrent IDs floating around the DHT belong to old or dead torrents with nobody online to share their details. Failing most of the time is normal; the ones that succeed are torrents people are actively sharing.'),
      faq('Why so many Russian, Chinese or Korean titles?', 'That is where BitTorrent is busiest. The map in Stats shows the same thing from the network side.'),
      faq('How big is the DHT, and how much of it do we see?', 'At any moment it has millions of computers. We see a large, steadily growing slice of them; “nodes alive” is how many answered or contacted us in the last 15 minutes.'),
      faq('Is this real-time?', 'Yes. The ring, graph, panels and feed update every second. The charts in Stats are built from per-minute measurements, and the network breakdowns refresh every 5 minutes.'),
      faq('Do you host or download torrents?', 'No. We only read the public details BitTorrent apps already share. Magnet links simply point back into the public network.'),
      faq('Why does a number suddenly drop to zero?', 'The crawler restarted, usually for an update. Look for the dashed “restart” line in Stats.'),
      faq('What are seeders and leechers here?', 'Estimates from asking the DHT, not exact counts, so treat them as a rough sense of popularity.'),
      faq('Does it work on my phone?', 'Yes. Use the buttons along the bottom to open each panel. The graph needs WebGL; if your browser lacks it, the ring still works.')),
    section('Glossary',
      h('dl', {},
        ...term('DHT', 'Distributed hash table. Here, the Mainline DHT: a shared address book spread over millions of BitTorrent apps.'),
        ...term('Node', 'One computer (one BitTorrent app) taking part in the DHT.'),
        ...term('Infohash', 'A torrent’s 40-character fingerprint, computed from its file list. It is how the network refers to a torrent.'),
        ...term('Magnet link', 'A link made from an infohash that lets a BitTorrent app find a torrent through the DHT.'),
        ...term('Swarm', 'Everyone sharing one torrent: seeders have the whole thing, leechers are still downloading.'),
        ...term('Keyspace', 'The full range of possible IDs; the ring draws it as a circle.'),
        ...term('BEP 51', 'An extension that lets a crawler ask a node for a sample of the torrents it knows about. It is how most torrents here are found.'))),
    section('Who runs this',
      p('The ', h('b', {}, 'Estudely'), ' community. Its sibling tool is ', ext('https://trace.esdy.cc/', 'Estudely Packet Explorer'), '.'),
      p('The approach builds on research by Wolchok and Halderman, ', h('i', {}, 'Crawling BitTorrent DHTs for Fun and Profit'), ' (USENIX WOOT 2010).'),
      p('Questions or feedback: ', ext(JOIN, 'estudely.com/join-us'), '. To flag a title, use Report this torrent in its details.'),
      h('div', { class: 'about-credit' }, ...creditNodes())),
  ]
}

let open: HTMLDialogElement | null = null

// openAbout shows the About overlay (one at a time) and returns it. Leaving
// #about by navigation (Back, Forward, a link) closes it, so the overlay
// never sits over a view the URL has moved on from.
export function openAbout(onClose?: () => void): HTMLDialogElement {
  if (open?.isConnected) return open
  const closeBtn = h('button', { class: 'close', 'aria-label': 'Close' }, '✕')
  const dlg = h('dialog', { class: 'about', 'aria-labelledby': 'about-title' },
    h('div', { class: 'about-head' }, h('h2', { id: 'about-title' }, 'What am I looking at?'), closeBtn),
    ...content())
  // Older browsers (and jsdom) lack a native dialog close(); remove either way.
  const nativeClose = typeof dlg.close === 'function' ? dlg.close.bind(dlg) : undefined
  dlg.close = () => {
    if (!dlg.isConnected) return
    if (nativeClose && dlg.open) { try { nativeClose() } catch { /* not modal */ } }
    dlg.remove()
    open = null
    window.removeEventListener('hashchange', onNavigate)
    window.removeEventListener('popstate', onNavigate)
    onClose?.()
  }
  const onNavigate = () => { if (!isAboutHash(location.hash)) dlg.close() }
  window.addEventListener('hashchange', onNavigate)
  window.addEventListener('popstate', onNavigate)
  closeBtn.addEventListener('click', () => dlg.close())
  dlg.addEventListener('cancel', e => { e.preventDefault(); dlg.close() }) // Esc
  onBackdropClick(dlg, () => dlg.close())
  document.body.append(dlg)
  if (typeof dlg.showModal === 'function') { try { dlg.showModal() } catch { dlg.setAttribute('open', '') } } else dlg.setAttribute('open', '')
  open = dlg
  markAboutSeen()
  return dlg
}

const SEEN = 'about-seen'

export function aboutSeen(): boolean {
  try { return localStorage.getItem(SEEN) === '1' } catch { return true }
}

export function markAboutSeen() {
  try { localStorage.setItem(SEEN, '1') } catch { /* ignore */ }
}
