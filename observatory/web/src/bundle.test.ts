import { describe, expect, it } from 'vitest'

// Every file that ships in the public bundle (sources and index.html; tests
// excluded).
const sources = {
  ...import.meta.glob(['./**/*.ts', './**/*.css', '!./**/*.test.ts'], { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob('../index.html', { query: '?raw', import: 'default', eager: true }),
} as Record<string, string>

describe('public bundle (#70)', () => {
  it('reads the shipped sources', () => {
    expect(Object.keys(sources)).toContain('./views/stats.ts')
    expect(Object.keys(sources)).toContain('../index.html')
  })
  it('names no internal host', () => {
    const host = ['oracle', 'mark', '15'].join('-')
    for (const [path, text] of Object.entries(sources)) expect(text.toLowerCase().includes(host), path).toBe(false)
  })
})

// staticImports lists the modules a source imports eagerly: import and
// export-from statements, but not dynamic import(), which Vite splits off.
function staticImports(text: string): string[] {
  return [...text.matchAll(/^\s*(?:import|export)\s[^'"`()]*?from\s+['"]([^'"]+)['"]|^\s*import\s+['"]([^'"]+)['"]/gm)].map(m => m[1] ?? m[2] ?? '')
}

function resolve(from: string, spec: string): string {
  const parts = from.split('/').slice(0, -1)
  for (const seg of spec.split('/')) {
    if (seg === '..') parts.pop()
    else if (seg !== '.') parts.push(seg)
  }
  const p = parts.join('/')
  return sources[p + '.ts'] !== undefined ? p + '.ts' : p
}

describe('first-load chunk (#50)', () => {
  it('does not pull in the country-code tables', () => {
    const seen = new Set<string>()
    const packages = new Set<string>()
    const walk = (file: string) => {
      if (seen.has(file)) return
      seen.add(file)
      for (const spec of staticImports(sources[file] ?? '')) {
        if (spec.startsWith('.')) walk(resolve(file, spec))
        else packages.add(spec)
      }
    }
    walk('./main.ts')
    expect(seen).toContain('./hud/hud.ts')
    expect(packages).not.toContain('i18n-iso-countries')
  })
})
