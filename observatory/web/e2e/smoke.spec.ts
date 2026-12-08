import { expect, test, type Page } from '@playwright/test'

// Collects everything the page logs as an error, so a test can assert none.
function watchErrors(page: Page): string[] {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(`pageerror: ${e.message}`))
  page.on('console', m => {
    if (m.type() !== 'error') return
    // The suite opens more sockets a minute than one visitor may (60 upgrades,
    // burst 20): that 429 is the limit working, the page falls back to polling,
    // and repeated tests reporting it to /api/client-error trip its burst limit too.
    if (/WebSocket connection to .*\/ws.* 429/.test(m.text())) return
    if (/status of 429/.test(m.text()) && m.location().url.endsWith('/api/client-error')) return
    errors.push(`console: ${m.text()}`)
  })
  return errors
}

test('loads, connects the live socket, and draws the ring', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto('/')
  await expect(page).toHaveTitle(/DHT Tracker/)
  // The /ws socket is up: the HUD says live, not connecting or polling.
  await expect(page.locator('.status')).toHaveAttribute('data-state', 'live', { timeout: 30_000 })
  const ring = page.locator('canvas[aria-label^="Keyspace ring"]')
  await expect(ring).toBeVisible()
  // The ring is drawn even before data arrives (outline, ticks): not a blank canvas.
  await expect.poll(() => ring.evaluate((c: HTMLCanvasElement) => {
    const d = c.getContext('2d')!.getImageData(0, 0, c.width, c.height).data
    let painted = 0
    for (let i = 3; i < d.length; i += 4) if (d[i]! > 0) painted++
    return painted
  }), { timeout: 15_000 }).toBeGreaterThan(500)
  expect(errors).toEqual([])
})

test('the graph view starts without errors and keeps its canvas', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto('/#graph')
  const canvas = page.locator('#lens canvas')
  await expect(canvas).toBeVisible({ timeout: 30_000 })
  const box = await canvas.boundingBox()
  expect(box!.width).toBeGreaterThan(200)
  expect(box!.height).toBeGreaterThan(200)
  // Give the GPU device a moment: a failure falls back to a list and logs.
  await page.waitForTimeout(1500)
  await expect(canvas).toBeVisible()
  expect(errors).toEqual([])
})

test('Stats renders charts and a search shows results or a clean empty state', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto('/#stats')
  await expect(page.locator('#lens figure').first()).toBeVisible({ timeout: 30_000 })
  await expect.poll(() => page.locator('#lens figure svg, #lens figure canvas').count()).toBeGreaterThan(0)
  await page.goto('/#search=ubuntu')
  await expect(page.locator('#lens h2, #lens figure').first()).toBeVisible({ timeout: 30_000 })
  expect(errors).toEqual([])
})

test('the About overlay opens and closes', async ({ page }) => {
  await page.goto('/')
  await page.getByRole('button', { name: 'About this site' }).click()
  const about = page.locator('dialog[open]')
  await expect(about).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('dialog[open]')).toHaveCount(0)
})

test('the view follows the URL', async ({ page }) => {
  await page.goto('/#ring')
  await expect(page.locator('canvas[aria-label^="Keyspace ring"]')).toBeVisible()
  await page.goto('/#stats')
  await expect(page.locator('canvas[aria-label^="Keyspace ring"]')).toHaveCount(0)
})

test('Lookup Lab shares the Observatory navigation and appearance', async ({ page }) => {
  const errors = watchErrors(page)
  await page.addInitScript(() => {
    if (!localStorage.getItem('dhtviz.settings.v1')) {
      localStorage.setItem('dhtviz.settings.v1', JSON.stringify({ theme: 'blueprint', weather: false }))
    }
  })
  await page.goto('/#ring')
  const header = page.getByRole('banner')
  await expect(header.getByRole('status')).toHaveText('live')
  const controls = header.getByRole('button')
  const liveControls = await controls.allTextContents()
  const search = header.getByRole('searchbox')
  await page.evaluate(() => document.fonts.ready.then(() => undefined))
  const liveSearch = await search.boundingBox()
  await page.getByRole('link', { name: 'Lookup Lab' }).click()
  await expect(page).toHaveURL(/\/lab$/)
  await expect(header.getByRole('status')).toHaveText('simulation')
  await expect(header.getByRole('link', { name: 'Lookup Lab' })).toHaveAttribute('aria-current', 'page')
  expect(await controls.allTextContents()).toEqual(liveControls)
  await page.evaluate(() => document.fonts.ready.then(() => undefined))
  expect(await search.boundingBox()).toEqual(liveSearch)
  await expect(page.locator('html')).toHaveAttribute('data-palette', 'blueprint')
  await page.getByRole('button', { name: 'Next round' }).click()
  await expect(page.locator('#round')).not.toHaveText(/^0\b/)
  await header.getByRole('button', { name: 'Open settings' }).click()
  await page.getByRole('group', { name: 'Theme', exact: true }).getByRole('button', { name: /VT320 Amber/ }).click()
  await page.keyboard.press('Escape')
  await header.getByRole('button', { name: /Graph/ }).click()
  await expect(page).toHaveURL(/\/#graph$/)
  await expect(page.locator('html')).toHaveAttribute('data-palette', 'vt320')
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('dhtviz.settings.v1')!).weather)).toBe(false)
  expect(errors).toEqual([])
})

test('starts a guided tour from the Lookup Lab', async ({ page }) => {
  await page.goto('/lab')
  await page.getByRole('button', { name: 'Open settings' }).click()
  await page.getByRole('tab', { name: 'Observatory' }).click()
  await page.getByRole('link', { name: /Guided tours/ }).click()
  await expect(page).toHaveURL(/\/#ring$/)
  const tour = page.getByRole('region', { name: 'Guided tour walkthrough' })
  await expect(tour).toContainText('Step 1 / 5')
  await tour.getByRole('button', { name: /Next/ }).click()
  await expect(page).toHaveURL(/\/#stats\/network$/)
  await expect(tour).toContainText('Step 2 / 5')
})

test.describe('phone viewport', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })

  test('places the Lookup Lab below the shared header', async ({ page }) => {
    await page.goto('/lab')
    const header = page.getByRole('banner')
    await expect(header.getByRole('status')).toHaveText('simulation')
    await expect(header.getByRole('searchbox')).toBeVisible()
    const step = page.getByRole('button', { name: 'Next round' })
    await step.click()
    expect((await step.boundingBox())!.y).toBeGreaterThanOrEqual((await header.boundingBox())!.height)
    await expect(page.locator('#query-count')).toHaveText('2')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  })

  test('has no horizontal scroll and shows the ring', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/')
    const ring = page.locator('canvas[aria-label^="Keyspace ring"]')
    await expect(ring).toBeVisible()
    const box = await ring.boundingBox()
    expect(box!.width).toBeGreaterThan(300)
    expect(box!.height).toBeGreaterThan(300)
    const overflow = await page.evaluate(() => ({
      doc: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      body: document.body.scrollWidth - document.body.clientWidth,
    }))
    expect(overflow.doc).toBeLessThanOrEqual(0)
    expect(overflow.body).toBeLessThanOrEqual(0)
    // The top bar fits the screen: its right edge is not past the viewport.
    const bar = await page.locator('.topbar').boundingBox()
    expect(bar!.x + bar!.width).toBeLessThanOrEqual(390)
    expect(errors).toEqual([])
  })

  test('form fields are 16 px, so iOS does not zoom on focus', async ({ page }) => {
    await page.goto('/')
    const size = await page.locator('.topbar input').evaluate(el => getComputedStyle(el).fontSize)
    expect(size).toBe('16px')
  })
})

test.describe('new views and routes', () => {
  for (const [route, what] of [
    ['/#stats/network', 'Network'], ['/#stats/protocol', 'Protocol'], ['/#stats/torrents', 'Torrents'], ['/#stats/trends', 'Trends'], ['/#stats/boards', 'Boards'],
  ] as const) {
    test(`Stats ${what} loads without console errors`, async ({ page }) => {
      const errors = watchErrors(page)
      await page.goto(route)
      await expect(page.locator('#lens figure').first()).toBeVisible({ timeout: 30_000 })
      await expect(page.locator('.stats-head [aria-pressed="true"]')).toHaveText(what)
      // Every figure has a title; none is left on a failure message.
      await expect(page.locator('.load-failed')).toHaveCount(0)
      expect(errors).toEqual([])
    })
  }

  test('the timelapse scrubber sits on the Network and Torrents tabs only', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/#stats/network')
    const group = page.getByRole('group', { name: 'Timelapse of the snapshot figures' })
    await expect(group).toBeVisible({ timeout: 30_000 })
    await expect(group.getByRole('button', { name: /play/ })).toBeVisible()
    await page.getByRole('button', { name: 'Trends' }).click()
    await expect(group).toBeHidden()
    expect(errors).toEqual([])
  })

  test('a "?" beside a figure opens the glossary at its topic', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/#stats/network')
    await expect(page.locator('#lens figure').first()).toBeVisible({ timeout: 30_000 })
    await page.locator('a.help[href="#learn/map"]').first().click()
    const dlg = page.locator('dialog[open]')
    await expect(dlg).toBeVisible()
    await expect(dlg.getByRole('heading', { name: 'Where the network lives' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.locator('dialog[open]')).toHaveCount(0)
    expect(errors).toEqual([])
  })

  for (const [route, heading] of [
    ['/#node', 'About this node'], ['/#api', 'Public API, feeds & badges'], ['/#country=DE', 'Country'], ['/#learn', 'Learn: what you are looking at'], ['/#learn/bep-33', 'Learn: what you are looking at'], ['/#learn/simulator', 'Learn: what you are looking at'], ['/#as=AS1136', 'Network owner'],
  ] as const) {
    test(`${route} opens its overlay`, async ({ page }) => {
      const errors = watchErrors(page)
      await page.goto(route)
      const dlg = page.locator('dialog[open]')
      await expect(dlg).toBeVisible({ timeout: 30_000 })
      const pattern = heading === 'Network owner' ? /Network|AS1136/ : heading === 'Country' ? /Germany|DE|Country/ : heading
      await expect(dlg.getByRole('heading', { level: 2 }).first()).toContainText(pattern)
      await page.keyboard.press('Escape')
      await expect(page.locator('dialog[open]')).toHaveCount(0)
      expect(errors).toEqual([])
    })
  }

  test('About this node shows the caps and no identity', async ({ page }) => {
    await page.goto('/#node')
    const dlg = page.locator('dialog[open]')
    await expect(dlg.getByText('Traffic against its caps')).toBeVisible({ timeout: 30_000 })
    await expect(dlg.getByText('Routing table')).toBeVisible()
    const text = (await dlg.textContent()) ?? ''
    expect(text).not.toMatch(/\b\d{1,3}(\.\d{1,3}){3}\b|[0-9a-f]{40}/)
  })

  test('Ring tools place an infohash, replay a lookup, toggle halo/sound, and save an image', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/')
    await page.getByText('Ring tools').click()
    await page.getByLabel('Infohash or magnet link to place on the ring').fill('magnet:?xt=urn:btih:' + '80'.padEnd(40, 'a'))
    await page.getByRole('button', { name: 'find' }).click()
    await expect(page.locator('.ring-out').first()).toContainText('is in slice 180 of 360', { timeout: 15_000 })
    await expect(page).toHaveURL(/#ring&key=80a+$/)
    // The same link reloads with the key highlighted.
    await page.reload()
    await page.getByText('Ring tools').click()
    await expect(page.locator('.ring-out').first()).toContainText('slice 180', { timeout: 15_000 })
    const haloBtn = page.getByRole('button', { name: /halo:/ })
    const soundBtn = page.getByRole('button', { name: /sound:/ })
    const summaryBoxClosed = await page.locator('.ring-tools > summary').boundingBox()
    const weatherBtn = page.locator('.weather-pill')
    if (await weatherBtn.isVisible()) {
      const wb = await weatherBtn.boundingBox()
      expect(wb!.x >= summaryBoxClosed!.x + summaryBoxClosed!.width - 1 || wb!.y >= summaryBoxClosed!.y + summaryBoxClosed!.height - 1).toBe(true)
      const bodyBox = await page.locator('.ring-tools-body').boundingBox()
      expect(wb!.y + wb!.height).toBeLessThanOrEqual(bodyBox!.y + 1)
    }
    // The connection status can reflow the header and move Ring tools as a
    // unit. Measure whether the toggles move within the panel itself.
    const toggleBounds = () => page.locator('.ring-tools-body').evaluate(panel => {
      const origin = panel.getBoundingClientRect()
      return Array.from(panel.querySelectorAll('.ring-toggle'), button => {
        const { x, y, width, height } = button.getBoundingClientRect()
        return { x: x - origin.x, y: y - origin.y, width, height }
      })
    })
    const before = await toggleBounds()
    await haloBtn.click()
    await expect(haloBtn).toHaveAttribute('aria-pressed', 'true')
    await soundBtn.click()
    await expect(soundBtn).toHaveAttribute('aria-pressed', 'true')
    expect(await toggleBounds()).toEqual(before)
    await expect(page.locator('.ring-sound-row select[aria-label="Sound mode"]')).toBeVisible()
    await page.getByRole('button', { name: /replay a lookup/ }).click()
    await expect(page.locator('.ring-out').nth(1)).toContainText(/No lookup has finished yet|toward slice/, { timeout: 15_000 })
    const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: /save image/ }).click()])
    expect(download.suggestedFilename()).toMatch(/^dht-observatory-\d{4}-\d{2}-\d{2}T\d{4}Z\.png$/)
    expect(errors).toEqual([])
  })

  test('Kademlia simulator, command palette, and kiosk mode work cleanly', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/#learn/simulator')
    const sim = page.locator('.kademlia-sim')
    await expect(sim).toBeVisible({ timeout: 30_000 })
    const logBefore = await sim.locator('.sim-log li').count()
    await sim.getByRole('button', { name: 'Step' }).click()
    await expect.poll(() => sim.locator('.sim-log li').count()).toBeGreaterThan(logBefore)
    await page.keyboard.press('Escape')

    await page.goto('/#ring')
    await page.keyboard.press('f')
    await expect(page.locator('html')).toHaveAttribute('data-kiosk', 'true')
    await expect(page.locator('.kiosk-exit')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.locator('html')).not.toHaveAttribute('data-kiosk', 'true')

    await page.getByRole('button', { name: 'Open command palette' }).click()
    const pal = page.locator('dialog.palette[open]')
    await expect(pal).toBeVisible()
    await pal.locator('.palette-input').fill('protocol')
    await pal.locator('.palette-input').press('Enter')
    await expect(page).toHaveURL(/#stats\/protocol$/)
    expect(errors).toEqual([])
  })

  test('feeds list torrents as RSS and JSON Feed, and refuse the adult category', async ({ request }) => {
    const rss = await request.get('/feeds/recent.xml?limit=5')
    expect(rss.status()).toBe(200)
    expect(rss.headers()['content-type']).toContain('application/rss+xml')
    expect(await rss.text()).toMatch(/^<\?xml[\s\S]*<rss version="2.0">[\s\S]*<channel>/)
    const json = await request.get('/feeds/recent.json?limit=5')
    expect(json.status()).toBe(200)
    expect(json.headers()['content-type']).toContain('application/feed+json')
    expect((await json.json()).version).toContain('jsonfeed.org')
    expect((await request.get('/feeds/recent.xml?category=adult')).status()).toBe(400)
    expect((await request.get('/feeds/recent.xml?nope=1')).status()).toBe(400)
  })

  test('the page advertises its feeds', async ({ page }) => {
    await page.goto('/')
    await expect(page.locator('link[rel="alternate"][type="application/rss+xml"]')).toHaveAttribute('href', '/feeds/recent.xml')
    await expect(page.locator('link[rel="alternate"][type="application/feed+json"]')).toHaveAttribute('href', '/feeds/recent.json')
  })

  test('the new aggregate endpoints answer with JSON and reject junk parameters', async ({ request }) => {
    for (const p of [
      '/api/snapshots', '/api/history', '/api/asns', '/api/countries', '/api/ecosystem',
      '/api/referrals', '/api/archive?days=30', '/api/keyspace', '/api/lookups',
      '/api/insights', '/api/leaderboards?window=24h', '/api/node',
    ]) {
      const r = await request.get(p)
      expect(r.status(), p).toBe(200)
      expect(r.headers()['content-type'], p).toContain('application/json')
      expect(r.headers()['cache-control'], p).toContain('public, max-age=')
      await r.json()
      expect((await request.get(p + (p.includes('?') ? '&' : '?') + 'junk=1')).status(), p).toBe(400)
    }
    expect((await request.get('/api/leaderboards?window=7d')).status()).toBe(400)
    expect((await request.get('/api/archive?days=7')).status()).toBe(400)
    expect((await request.get('/api/search?ext=bad!')).status()).toBe(400)
    expect((await request.get('/api/search?ext=iso&scraped=1')).status()).toBe(200)

    const badge = await request.get('/badge.svg')
    expect(badge.status()).toBe(200)
    expect(badge.headers()['content-type']).toContain('image/svg+xml')
    expect(badge.headers()['x-frame-options']).toBe('DENY')
    expect(await badge.text()).toContain('<svg')
    expect((await request.get('/badge.svg?metric=bogus')).status()).toBe(400)
    expect((await request.get('/badge.svg?label=bad%0Aline')).status()).toBe(400)
  })

  test('Observatory v3 overlays (Settings, Terminal, Wire, Almanac, Compare, Tour) work cleanly', async ({ page }) => {
    const errors = watchErrors(page)
    await page.goto('/#settings')
    const settingsDlg = page.locator('dialog.settings-dialog[open]')
    await expect(settingsDlg).toBeVisible({ timeout: 30_000 })
    await settingsDlg.getByRole('button', { name: /VT320 Amber/ }).first().click()
    await expect(page.locator('html')).toHaveAttribute('data-palette', 'vt320')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    await settingsDlg.getByRole('button', { name: /System/ }).first().click()
    await page.keyboard.press('Escape')
    await expect(settingsDlg).toHaveCount(0)

    await page.goto('/#terminal')
    const termDlg = page.locator('dialog.terminal-dialog[open]')
    await expect(termDlg).toBeVisible({ timeout: 30_000 })
    await termDlg.getByRole('textbox', { name: 'Terminal command' }).fill('hash hello world')
    await termDlg.getByRole('button', { name: 'Run' }).click()
    await expect(termDlg.locator('.term-out')).toContainText('2aae6c35c94fcfb415dbe95f408b9ce91ee846ed', { timeout: 15_000 })
    await page.keyboard.press('Escape')
    await expect(termDlg).toHaveCount(0)
    await expect(page).not.toHaveURL(/#terminal/)

    for (const [route, sel, text] of [
      ['/#wire', 'dialog.wire-dialog[open]', 'KRPC Wire Teletype'],
      ['/#almanac', 'dialog.almanac-dialog[open]', 'The Mainline DHT Broadsheet'],
      ['/#compare=DE,US', 'dialog.compare-dialog[open]', 'Compare'],
    ] as const) {
      await page.goto(route)
      const dlg = page.locator(sel)
      await expect(dlg).toBeVisible({ timeout: 30_000 })
      await expect(dlg).toContainText(text)
      await page.keyboard.press('Escape')
      await expect(dlg).toHaveCount(0)
      await expect(page).toHaveURL(/\/(#ring)?$/)
    }

    await page.goto('/#tour')
    const dock = page.locator('.tour-dock')
    await expect(dock).toBeVisible({ timeout: 30_000 })
    await expect(dock).toContainText('Step 1 / 5')
    await dock.getByRole('button', { name: /Next/ }).click()
    await expect(dock).toContainText('Step 2 / 5')
    await dock.getByRole('button', { name: 'Close guided tour' }).click()
    await expect(dock).toHaveCount(0)
    expect(errors).toEqual([])
  })

  test('Terminal curl routes, Prometheus metrics, /api/wire, and /og images respond cleanly', async ({ request }) => {
    for (const p of [
      '/txt?plain=1', '/help?plain=1', '/oneline?plain=1', '/map?plain=1', '/ring?plain=1',
      '/hash/hello%20world?plain=1', '/metrics.txt',
      '/live?once=1&plain=1', '/seismo?once=1&plain=1', '/wire?once=1&plain=1',
    ]) {
      const r = await request.get(p)
      expect(r.status(), p).toBe(200)
      expect((await r.text()).length, p).toBeGreaterThan(20)
    }
    const cmp = await request.get('/compare/DE/US?plain=1')
    expect([200, 404]).toContain(cmp.status())
    expect(await cmp.text()).toMatch(/COUNTRY DUEL|Could not compare DE vs US/)
    const wireJson = await request.get('/api/wire?limit=10')
    expect(wireJson.status()).toBe(200)
    expect(wireJson.headers()['content-type']).toContain('application/json')
    await wireJson.json()

    const ogPng = await request.get('/og.png')
    expect(ogPng.status()).toBe(200)
    expect(ogPng.headers()['content-type']).toContain('image/png')
    const ogSvg = await request.get('/og.svg')
    expect(ogSvg.status()).toBe(200)
    expect(ogSvg.headers()['content-type']).toContain('image/svg+xml')
  })
})

test.describe('phone viewport: new views', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })

  for (const route of ['/#stats/protocol', '/#stats/trends', '/#stats/boards', '/#stats/torrents', '/#node', '/#api', '/#country=DE', '/#learn', '/#learn/simulator', '/#settings', '/#terminal', '/#wire', '/#almanac', '/#compare=DE,US']) {
    test(`${route} has no horizontal scroll`, async ({ page }) => {
      const errors = watchErrors(page)
      await page.goto(route)
      await expect(page.locator('#lens figure, dialog[open]').first()).toBeVisible({ timeout: 30_000 })
      const over = await page.evaluate(() => ({
        doc: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        stats: (() => { const v = document.querySelector('.stats-view'); return v ? v.scrollWidth - v.clientWidth : 0 })(),
        dialog: (() => { const d = document.querySelector('dialog[open]'); return d ? d.scrollWidth - d.clientWidth : 0 })(),
      }))
      expect(over.doc).toBeLessThanOrEqual(0)
      expect(over.stats).toBeLessThanOrEqual(0)
      expect(over.dialog).toBeLessThanOrEqual(0)
      expect(errors).toEqual([])
    })
  }

  test('the open Ring tools fit the screen', async ({ page }) => {
    await page.goto('/')
    await page.getByText('Ring tools').click()
    const box = await page.locator('.ring-tools-body').boundingBox()
    expect(box!.x).toBeGreaterThanOrEqual(0)
    expect(box!.x + box!.width).toBeLessThanOrEqual(390)
    const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
    expect(over).toBeLessThanOrEqual(0)
  })
})
