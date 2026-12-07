import { describe, expect, it } from 'vitest'
import raw from './styles.css?raw'
import { must } from './must'

const css = raw.replace(/\/\*[\s\S]*?\*\//g, '') // comments out

// declsFor returns the declaration blocks of every rule whose selector list
// includes sel exactly (at any nesting level, media queries included).
function declsFor(sel: string, text = css): string[] {
  const out: string[] = []
  for (const m of text.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selectors = (m[1] ?? '').split(',').map((s: string) => s.trim())
    if (selectors.includes(sel)) out.push(m[2] ?? '')
  }
  return out
}

// mediaBlock returns the body of the first @media rule whose prelude
// contains query.
function mediaBlock(query: string): string {
  const at = css.indexOf(`@media ${query}`)
  if (at < 0) return ''
  let depth = 0
  const start = css.indexOf('{', at)
  for (let i = start; i < css.length; i++) {
    if (css[i] === '{') depth++
    else if (css[i] === '}' && --depth === 0) return css.slice(start + 1, i)
  }
  return ''
}

const px = (decls: string[], prop: string) => Math.max(0, ...decls.flatMap(d => [...d.matchAll(new RegExp(`(?:^|;)\\s*${prop}:\\s*(\\d+)px`, 'g'))].map(m => Number(m[1]))))

describe('styles.css layout', () => {
  it('places the graph legend below the measured top bar at every width (#7)', () => {
    const tops = declsFor('.graph-legend').flatMap(d => [...d.matchAll(/(?:^|;)\s*top:\s*([^;]+)/g)].map(m => (m[1] ?? '').trim()))
    expect(tops.length).toBeGreaterThan(0)
    for (const t of tops) expect(t).toContain('var(--top-h')
  })
  it('gives touch targets at least 44 px in the phone layout (#32)', () => {
    // Rules that apply at phone widths: the phone block and the sheet layout's.
    const phone = mediaBlock('(max-width: 720px)') + mediaBlock('(max-width: 1024px)')
    expect(phone).not.toBe('')
    for (const sel of ['button', '.topbar input', 'select']) expect(px(declsFor(sel, phone), 'min-height'), sel).toBeGreaterThanOrEqual(44)
    // icon-only buttons: collapse (–/+), dismiss and close (✕)
    for (const sel of ['.panel-head > button', '.hint .close']) {
      expect(px(declsFor(sel, phone), 'min-width'), sel).toBeGreaterThanOrEqual(44)
      expect(px(declsFor(sel, phone), 'min-height'), sel).toBeGreaterThanOrEqual(44)
    }
  })
  it('uses bottom sheets up to tablet width, so the panels leave the ring visible (#33)', () => {
    const sheets = mediaBlock('(max-width: 1024px)')
    expect(sheets).not.toBe('')
    for (const sel of ['.kpis', '.tabs', '.sparks', '.feed']) {
      const d = declsFor(sel, sheets).join(';')
      expect(d, sel).toMatch(/bottom:\s*0/)
      expect(d, sel).toMatch(/display:\s*none/)
    }
    expect(declsFor('.sheetbar', sheets).length).toBeGreaterThan(0)
    expect(declsFor('.sheetbar', mediaBlock('(min-width: 1025px)')).join(';')).toMatch(/display:\s*none/)
    // touch targets follow the sheet layout (tablets are touch devices too)
    expect(px(declsFor('button', sheets), 'min-height')).toBeGreaterThanOrEqual(44)
  })
  it('unsticks the stats header below tablet width so wrapped controls do not freeze the screen', () => {
    const sheets = mediaBlock('(max-width: 1024px)')
    expect(declsFor('.stats-top', sheets).join(';')).toMatch(/position:\s*static/)
  })
})

// Colour tokens of a theme block (the custom properties it declares).
function tokens(block: string): Record<string, string> {
  return Object.fromEntries([...block.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(m => [m[1] ?? '', (m[2] ?? '').trim()]))
}
type RGBA = [number, number, number, number]
function parse(c: string): RGBA {
  const hex = /^#([0-9a-f]{6})$/i.exec(c)
  if (hex) return [0, 2, 4].map(i => parseInt(must(hex[1]).slice(i, i + 2), 16)).concat(1) as RGBA
  const fn = /^rgba?\(([^)]+)\)$/.exec(c)
  if (fn) { const v = must(fn[1]).split(',').map(Number); return [v[0] ?? 0, v[1] ?? 0, v[2] ?? 0, v[3] ?? 1] }
  throw new Error('colour ' + c)
}
const over = (top: RGBA, under: RGBA): RGBA => [0, 1, 2].map(i => (top[i] ?? 0) * top[3] + (under[i] ?? 0) * (1 - top[3])).concat(1) as RGBA
const lum = (c: RGBA) => {
  const [r = 0, g = 0, b = 0] = c.slice(0, 3).map(v => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4 })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const contrast = (a: RGBA, b: RGBA) => { const [x = 0, y = 0] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05) }

describe('styles.css contrast (#62)', () => {
  const light = tokens(must(declsFor(':root')[0]))
  const dark = tokens(must(declsFor(':root[data-theme="dark"]')[0]))
  const darkAuto = tokens(must(declsFor(':root:not([data-theme="light"])', mediaBlock('(prefers-color-scheme: dark)'))[0]))
  const lcd = tokens(must(declsFor(':root[data-palette="lcd"]')[0]))
  const mono = tokens(must(declsFor(':root[data-palette="mono"]')[0]))
  const vt320 = tokens(must(declsFor(':root[data-palette="vt320"]')[0]))
  const phosphor = tokens(must(declsFor(':root[data-palette="phosphor"]')[0]))
  const blueprint = tokens(must(declsFor(':root[data-palette="blueprint"]')[0]))

  it('keeps the system dark theme and the chosen dark theme identical', () => {
    expect(darkAuto).toEqual(dark)
  })
  for (const [name, t] of [['light', light], ['dark', dark], ['lcd', lcd], ['mono', mono], ['vt320', vt320], ['phosphor', phosphor], ['blueprint', blueprint]] as const) {
    it(`${name}: muted text on a panel stays at 4.5:1 or more, whatever the ring draws under it`, () => {
      // The panel is translucent; the worst case under it is the ring's
      // ink-filled waves (or the plain background).
      for (const under of ['--ink', '--bg', '--blue', '--rust']) {
        const panel = over(parse(must(t['--panel'])), parse(must(t[under])))
        expect(contrast(parse(must(t['--muted'])), panel), `muted over panel over ${under}`).toBeGreaterThanOrEqual(4.5)
        expect(contrast(parse(must(t['--ink'])), panel), `ink over panel over ${under}`).toBeGreaterThanOrEqual(4.5)
      }
      expect(contrast(parse(must(t['--muted'])), parse(must(t['--bg'])))).toBeGreaterThanOrEqual(4.5)
    })
    it(`${name}: the graph's "other" colour has at least 3:1 against the background`, () => {
      expect(contrast(parse(must(t['--cat-other'])), parse(must(t['--bg'])))).toBeGreaterThanOrEqual(3)
    })
  }
  it('sets small uppercase labels at 11 px or more', () => {
    expect(px(declsFor('.label'), 'font-size')).toBeGreaterThanOrEqual(11)
  })
})

describe('detail dialog header (#49)', () => {
  it('keeps the header, with its close button, in view while the dialog scrolls', () => {
    expect(declsFor('dialog.detail .detail-head').some(d => /position:\s*sticky/.test(d) && /top:\s*0/.test(d))).toBe(true)
  })
})

describe('styles.css: accessibility and devices', () => {
  it('fills a pressed button, not just its border, so the state shows in both themes', () => {
    const d = declsFor('button[aria-pressed="true"]').join(';')
    expect(d).toMatch(/background:\s*color-mix\(in srgb, var\(--ink\)/)
  })
  it('keeps form fields at 16 px on phones, so iOS does not zoom on focus', () => {
    const phone = mediaBlock('(max-width: 720px)')
    for (const sel of ['input', 'select']) {
      expect(declsFor(sel, phone).join(';'), sel).toMatch(/font-size:\s*16px/)
    }
  })
  it('pads the top bar, footer, sheet bar and sheets by the safe-area insets', () => {
    expect(css).toMatch(/--sat:\s*env\(safe-area-inset-top/)
    expect(css).toMatch(/--sab:\s*env\(safe-area-inset-bottom/)
    const bar = declsFor('.topbar').join(';')
    expect(bar).toContain('var(--sat)')
    expect(bar).toContain('var(--sal)')
    expect(bar).toContain('var(--sar)')
    const sheets = mediaBlock('(max-width: 1024px)')
    for (const sel of ['.sheetbar', '.kpis', '.hud > .footer']) expect(declsFor(sel, sheets).join(';'), sel).toMatch(/var\(--sa[bl]\)/)
    expect(declsFor('.hud[data-sheet="none"] .sheetbar', sheets).join(';')).toContain('var(--sab)')
  })
  it('styles list rows as buttons, so the markup change looks the same', () => {
    expect(declsFor('.feed li > button').join(';')).toContain('display: grid')
    expect(declsFor('.tlist li > button').join(';')).toContain('grid-template-columns')
  })
  it('underlines action links such as place on ring beside magnet actions', () => {
    expect(declsFor('.action-link').join(';')).toMatch(/text-decoration:\s*underline/)
  })
})
