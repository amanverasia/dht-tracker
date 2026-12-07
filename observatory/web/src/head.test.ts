import { describe, expect, it } from 'vitest'
import html from '../index.html?raw'

const publicFiles = Object.keys(import.meta.glob('../public/*', { query: '?url' }))
const ORIGIN = 'https://dht-tracker.esdy.cc'

// Same-origin assets only (no CDN), and each must exist under public/ so the
// production build copies it into dist/ and the Go binary embeds it.
const refs = (re: RegExp) => [...html.matchAll(re)].map(m => m[1]!)

describe('index.html icons and share image', () => {
  const hrefs = refs(/<link rel="(?:icon|apple-touch-icon)"[^>]*href="([^"]+)"/g)
  const images = refs(/<meta (?:property="og:image"|name="twitter:image") content="([^"]+)"/g)
  it('links a favicon', () => expect(hrefs).toContain('/favicon.svg'))
  it('has og:image and twitter:image with alt text', () => {
    expect(images).toHaveLength(2)
    expect(html).toContain('property="og:image:alt"')
  })
  it('uses absolute same-origin URLs for share images (scrapers ignore relative ones)', () => {
    for (const u of images) expect(u.startsWith(ORIGIN + '/')).toBe(true)
  })
  it('ships every referenced file in public/', () => {
    for (const p of [...hrefs, ...images.map(u => u.slice(ORIGIN.length))]) {
      expect(p.startsWith('/')).toBe(true)
      expect(publicFiles, p).toContain('../public' + p)
    }
  })

  it('sets the browser theme colour for light and dark', () => {
    expect(html).toMatch(/<meta name="theme-color" content="#[0-9a-f]{6}" media="\(prefers-color-scheme: light\)">/i)
    expect(html).toMatch(/<meta name="theme-color" content="#[0-9a-f]{6}" media="\(prefers-color-scheme: dark\)">/i)
  })
  it('tells visitors without JavaScript why the page is empty', () => {
    expect(html).toMatch(/<noscript>[\s\S]*JavaScript[\s\S]*<\/noscript>/)
  })
})
