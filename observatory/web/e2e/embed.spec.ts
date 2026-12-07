import { expect, test } from '@playwright/test'

// The embeddable card, framed by another site. The "other site" is a
// fulfilled request, which Chromium treats as public; its local-network checks
// would refuse it framing this loopback server (a test-setup artefact, not a
// policy of ours), so they are switched off for this file.
test.use({ launchOptions: { args: ['--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWarn,BlockInsecurePrivateNetworkRequests,PrivateNetworkAccessSendPreflights'] } })

test('only /embed may be framed; it shows live numbers inside an iframe', async ({ page, request, baseURL }) => {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(`pageerror: ${e.message}`))
  page.on('console', m => { if (m.type() === 'error') errors.push(`console: ${m.text()}`) })
  const embed = await request.get('/embed')
  expect(embed.headers()['content-security-policy']).toContain('frame-ancestors *')
  expect(embed.headers()['x-frame-options']).toBeUndefined()
  const home = await request.get('/')
  expect(home.headers()['content-security-policy']).toContain("frame-ancestors 'none'")
  expect(home.headers()['x-frame-options']).toBe('DENY')
  // A page on another origin embeds it: the card draws and fills in.
  await page.route('http://localhost:8123/', route => route.fulfill({ contentType: 'text/html', body: `<iframe src="${baseURL}/embed" title="card" width="320" height="260"></iframe>` }))
  await page.goto('http://localhost:8123/')
  const frame = page.frameLocator('iframe[title="card"]')
  await expect(frame.getByRole('main', { name: 'Live DHT statistics' })).toBeVisible({ timeout: 30_000 })
  await expect(frame.locator('.dot')).toHaveAttribute('data-state', 'live', { timeout: 30_000 })
  await expect(frame.locator('dd').first()).not.toHaveText('—')
  expect(errors).toEqual([])
})
