import { getArchive, getBoards, getCountries, getDistributions, getEcosystem, getKeyspace } from '../api'
import { rankRows } from '../charts/rank'
import { h } from '../dom'
import { bytes, clip, count, pct } from '../format'
import { download, stamp } from '../lenses/image'
import { parseHash } from '../lenses/route'
import { summarizeWeather } from '../lenses/weather'
import { openPanel } from '../overlay'
import type { Store } from '../store'
import { cssVar } from '../theme'
import type { Bucket, Torrent } from '../types'

interface AlmanacData {
  at: Date
  nodesAlive: number
  countriesCount: number
  bep51Pct: number
  bep42Pct: number
  weatherHeadline: string
  countries: Bucket[]
  asns: Bucket[]
  clients: Bucket[]
  swarms: Torrent[]
  latestPeak: number
  latestTorrents: number
  latestDay: string
}

function drawBroadsheetPNG(data: AlmanacData): HTMLCanvasElement | undefined {
  const cv = document.createElement('canvas')
  cv.width = 1200
  cv.height = 1500
  const ctx = cv.getContext('2d')
  if (!ctx) return undefined

  const bg = cssVar('--paper') || '#faf8f3'
  const ink = cssVar('--ink') || '#1c1b19'
  const muted = cssVar('--muted') || '#6b675e'
  const hair = cssVar('--hair') || '#d8d2c4'
  const blue = cssVar('--blue') || '#2b4c7e'
  const rust = cssVar('--rust') || '#c2410c'

  ctx.fillStyle = bg
  ctx.fillRect(0, 0, cv.width, cv.height)
  ctx.strokeStyle = ink
  ctx.lineWidth = 2
  ctx.strokeRect(36, 36, cv.width - 72, cv.height - 72)

  ctx.fillStyle = muted
  ctx.font = '14px "IBM Plex Mono", monospace'
  ctx.textAlign = 'left'
  ctx.fillText('ESTUDELY · THE DHT BROADSHEET', 64, 78)
  ctx.textAlign = 'right'
  ctx.fillText(stamp(data.at), cv.width - 64, 78)

  ctx.textAlign = 'center'
  ctx.fillStyle = ink
  ctx.font = '600 44px "Source Serif 4 Variable", Georgia, serif'
  ctx.fillText('Mainline DHT Almanac Edition', cv.width / 2, 134)

  ctx.strokeStyle = ink
  ctx.lineWidth = 1.5
  ctx.beginPath()
  ctx.moveTo(64, 158)
  ctx.lineTo(cv.width - 64, 158)
  ctx.stroke()

  const headline: [string, string][] = [
    ['ALIVE NODES', count(data.nodesAlive)],
    ['COUNTRIES (>=5)', count(data.countriesCount)],
    ['BEP 51 INDEXING', `${data.bep51Pct.toFixed(1)}%`],
    ['BEP 42 SECURITY', `${data.bep42Pct.toFixed(1)}%`],
  ]
  ctx.textAlign = 'left'
  headline.forEach(([lbl, val], i) => {
    const x = 64 + i * 270
    ctx.fillStyle = muted
    ctx.font = '13px "IBM Plex Mono", monospace'
    ctx.fillText(lbl, x, 194)
    ctx.fillStyle = i % 2 === 0 ? blue : rust
    ctx.font = '600 32px "IBM Plex Mono", monospace'
    ctx.fillText(val, x, 234)
  })

  ctx.strokeStyle = hair
  ctx.beginPath()
  ctx.moveTo(64, 260)
  ctx.lineTo(cv.width - 64, 260)
  ctx.stroke()

  const drawList = (title: string, rows: [string, string][], x: number, y: number, w: number) => {
    ctx.fillStyle = ink
    ctx.font = '600 20px "Source Serif 4 Variable", Georgia, serif'
    ctx.textAlign = 'left'
    ctx.fillText(title, x, y)
    rows.slice(0, 8).forEach(([k, v], i) => {
      const ry = y + 36 + i * 34
      ctx.fillStyle = ink
      ctx.font = '15px "IBM Plex Mono", monospace'
      ctx.textAlign = 'left'
      ctx.fillText(clip(k, 30), x, ry)
      ctx.fillStyle = muted
      ctx.textAlign = 'right'
      ctx.fillText(v, x + w, ry)
      ctx.strokeStyle = hair
      ctx.beginPath()
      ctx.moveTo(x, ry + 10)
      ctx.lineTo(x + w, ry + 10)
      ctx.stroke()
    })
  }

  drawList('Top Countries', data.countries.map(c => [c.label || c.key, count(c.count)]), 64, 310, 500)
  drawList('Top Networks (ASNs)', data.asns.map(a => [a.label ? `${a.key} ${a.label}` : a.key, count(a.count)]), 636, 310, 500)
  drawList('Client Share', data.clients.map(c => [c.label || c.key, count(c.count)]), 64, 670, 500)
  drawList('24h Largest Swarms (Non-Adult)', data.swarms.map(t => [t.name, `${count(t.seeders)}S · ${bytes(t.size)}`]), 636, 670, 500)

  ctx.textAlign = 'left'
  ctx.fillStyle = ink
  ctx.font = '600 20px "Source Serif 4 Variable", Georgia, serif'
  ctx.fillText('Keyspace Weather & Archive Bulletin', 64, 1050)
  ctx.fillStyle = muted
  ctx.font = '16px "IBM Plex Mono", monospace'
  ctx.fillText(clip(data.weatherHeadline, 96), 64, 1086)
  if (data.latestDay) {
    ctx.fillText(`Macro Archive (${data.latestDay}): peak ${count(data.latestPeak)} alive · ${count(data.latestTorrents)} torrents indexed`, 64, 1118)
  }

  ctx.strokeStyle = ink
  ctx.beginPath()
  ctx.moveTo(64, 1410)
  ctx.lineTo(cv.width - 64, 1410)
  ctx.stroke()
  ctx.fillStyle = rust
  ctx.font = '14px "IBM Plex Mono", monospace'
  ctx.fillText('dht-tracker.esdy.cc · Zero IP addresses published · Adult titles hidden', 64, 1442)
  ctx.textAlign = 'right'
  ctx.fillText('ESTUDELY', cv.width - 64, 1442)
  return cv
}

function listSection(title: string, rows: [string, string, string?][]): HTMLElement {
  return h('section', { class: 'broadsheet-col' },
    h('h3', {}, title),
    rows.length
      ? h('ol', { class: 'broadsheet-list' }, ...rows.map(([label, metric, href]) => h('li', {},
          href ? h('a', { href, class: 'entity-link' }, clip(label, 42)) : h('span', {}, clip(label, 42)),
          h('span', { class: 'num' }, metric),
        )))
      : h('p', { class: 'label' }, 'Telemetry pending.'),
  )
}

export function show(hooks: { onClose: () => void; store?: Store }) {
  const panel = openPanel({
    id: 'almanac',
    title: 'The DHT Broadsheet',
    isOwn: hash => parseHash(hash).overlay?.kind === 'almanac',
    onClose: hooks.onClose,
  })
  panel.dialog.classList.add('almanac-dialog')
  panel.body.replaceChildren(h('p', { role: 'status' }, 'Typesetting current edition…'))

  Promise.all([
    getDistributions().catch(() => undefined),
    getCountries().catch(() => undefined),
    getEcosystem().catch(() => undefined),
    getKeyspace().catch(() => undefined),
    getBoards('24h').catch(() => undefined),
    getArchive(30).catch(() => undefined),
  ]).then(([snap, countriesRes, eco, ks, boards, archive]) => {
    if (!panel.dialog.isConnected) return
    const now = new Date((snap?.at || countriesRes?.at || Math.floor(Date.now() / 1000)) * 1000)
    const nodesAlive = hooks.store?.state.kpi.nodesAlive || countriesRes?.total || eco?.total || 0
    const weather = summarizeWeather(ks)
    const cleanSwarms = (boards?.swarms ?? []).filter(t => !t.masked && t.category.toLowerCase() !== 'adult').slice(0, 8)
    const rollups = archive?.rollups ?? []
    const latestRollup = rollups[rollups.length - 1]
    const countries = snap?.countries ?? []
    const asns = snap?.asns ?? []
    const clients = snap?.clients ?? []

    const data: AlmanacData = {
      at: now,
      nodesAlive,
      countriesCount: countriesRes?.countries?.length ?? countries.length,
      bep51Pct: eco?.bep51Pct ?? 0,
      bep42Pct: eco?.bep42Pct ?? 0,
      weatherHeadline: weather.headline,
      countries: countries.slice(0, 8),
      asns: asns.slice(0, 8),
      clients: clients.slice(0, 8),
      swarms: cleanSwarms,
      latestPeak: latestRollup?.nodesAlivePeak ?? 0,
      latestTorrents: latestRollup?.torrentsIndexed ?? 0,
      latestDay: latestRollup?.day ?? '',
    }

    const printBtn = h('button', { type: 'button', class: 'btn-inline' }, '⎙ Print / PDF')
    printBtn.addEventListener('click', () => window.print())
    const pngBtn = h('button', { type: 'button', class: 'btn-inline' }, '⤓ Save Broadsheet PNG')
    pngBtn.addEventListener('click', () => {
      const cv = drawBroadsheetPNG(data)
      if (cv) void download(cv, `dht-broadsheet-${now.toISOString().slice(0, 10)}.png`)
    })

    const countryRows: [string, string, string?][] = rankRows(data.countries, 8).map(r => {
      const match = data.countries.find(c => (c.label || c.key) === r.label || c.key === r.label)
      const code = match?.key ?? r.label
      return [r.label, `${count(r.count)} · ${pct(r.share)}`, `#country=${code.toUpperCase()}`]
    })
    const asnRows: [string, string, string?][] = (data.asns ?? []).slice(0, 8).map(a => [
      a.label ? `${a.key} ${a.label}` : a.key,
      count(a.count),
      `#as=${encodeURIComponent(a.key)}`,
    ])
    const clientRows: [string, string, string?][] = rankRows(data.clients, 8).map(c => [c.label, `${count(c.count)} · ${pct(c.share)}`])
    const swarmRows: [string, string, string?][] = cleanSwarms.map(t => [
      t.name,
      `${count(t.seeders)}S · ${bytes(t.size)}`,
      `#t=${t.infohash}`,
    ])

    panel.body.replaceChildren(
      h('div', { class: 'almanac-actions no-print' },
        printBtn,
        pngBtn,
        h('a', { href: '/og.png', target: '_blank', rel: 'noopener', class: 'btn-inline' }, '▣ Live OG Card'),
      ),
      h('article', { class: 'broadsheet' },
        h('header', { class: 'broadsheet-mast' },
          h('div', { class: 'broadsheet-kicker' }, h('span', {}, 'ESTUDELY OBSERVATORY PRESS'), h('span', { class: 'num' }, stamp(now))),
          h('h1', { class: 'broadsheet-title' }, 'The Mainline DHT Broadsheet'),
          h('p', { class: 'broadsheet-lead' },
            `${count(nodesAlive)} alive nodes across ${data.countriesCount} active countries · BEP 51 indexing ${data.bep51Pct.toFixed(1)}% · BEP 42 security ${data.bep42Pct.toFixed(1)}%.`),
        ),
        h('div', { class: 'broadsheet-grid' },
          listSection('Active Countries', countryRows),
          listSection('Autonomous Systems', asnRows),
          listSection('Client Implementations', clientRows),
          listSection('Top 24h Non-Adult Swarms', swarmRows),
        ),
        h('footer', { class: 'broadsheet-foot' },
          h('p', {}, h('b', {}, 'Keyspace Weather: '), weather.headline),
          latestRollup
            ? h('p', {}, h('b', {}, `Macro Archive (${latestRollup.day}): `), `peak ${count(latestRollup.nodesAlivePeak)} alive nodes, ${count(latestRollup.torrentsIndexed)} torrents indexed (${bytes(latestRollup.bytesIndexed)}).`)
            : null,
          h('p', { class: 'label' }, 'All telemetry strictly excludes IP addresses and port numbers; adult/masked torrent titles are omitted from public broadsheets.'),
        ),
      ),
    )
  })
}
