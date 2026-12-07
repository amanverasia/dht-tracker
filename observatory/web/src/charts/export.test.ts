// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { primaryFigureSVG, toCSV } from './export'

describe('export helpers', () => {
  it('formats CSV with CRLF, quoting, and formula neutralization', () => {
    const csv = toCSV(
      ['name', 'formula', 'note'],
      [
        ['ubuntu.iso', '=HYPERLINK("bad")', 'hello, "world"'],
        ['debian', '+1+1', '-cmd\nline'],
        ['arch', '@SUM(A1)', '\tprefixed'],
      ],
    )
    const lines = csv.split('\r\n')
    expect(lines[0]).toBe('name,formula,note')
    expect(lines[1]).toBe('ubuntu.iso,"\'=HYPERLINK(""bad"")","hello, ""world"""')
    expect(lines[2]).toBe("debian,'+1+1,\"'-cmd\nline\"")
    expect(lines[3]).toBe("arch,'@SUM(A1),'\tprefixed")
  })

  it('finds the primary chart SVG while skipping help icons', () => {
    const fig = document.createElement('figure')
    const helpSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
    helpSvg.setAttribute('class', 'help-icon')
    helpSvg.setAttribute('width', '15')
    fig.append(helpSvg)
    expect(primaryFigureSVG(fig)).toBeNull()

    const chartSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
    chartSvg.setAttribute('width', '480')
    fig.append(chartSvg)
    expect(primaryFigureSVG(fig)).toBe(chartSvg)
  })
})
