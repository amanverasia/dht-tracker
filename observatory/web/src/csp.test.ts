import { describe, expect, it } from 'vitest'
import html from '../index.html?raw'

// The server's CSP allows scripts only from the site itself (script-src
// 'self', see internal/api/server.go), so index.html must not inline any.
describe('index.html under the CSP', () => {
  it('has no inline scripts or event-handler attributes', () => {
    const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)]
    expect(scripts.length).toBeGreaterThan(0)
    for (const [, attrs, body] of scripts) {
      expect(attrs).toMatch(/\bsrc=/)
      expect((body ?? '').trim()).toBe('')
    }
    expect(html).not.toMatch(/\son[a-z]+\s*=/i)
  })

  it('loads nothing from Google: fonts are self-hosted', () => {
    expect(html).not.toMatch(/googleapis|gstatic|google/i)
  })
})
