import { cssVar } from '../theme'

function escapeCSVCell(val: string): string {
  const safe = /^[=+\-@\t\r]/.test(val) ? `'${val}` : val
  if (/[",\r\n]/.test(safe)) return `"${safe.replace(/"/g, '""')}"`
  return safe
}

export function toCSV(headers: string[], rows: string[][]): string {
  const lines = [headers.map(escapeCSVCell).join(',')]
  for (const r of rows) {
    lines.push(headers.map((_, i) => escapeCSVCell(r[i] ?? '')).join(','))
  }
  return lines.join('\r\n') + '\r\n'
}

export function downloadCSV(filename: string, headers: string[], rows: string[][]): void {
  const blob = new Blob([toCSV(headers, rows)], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function primaryFigureSVG(el: Element): SVGSVGElement | null {
  const svgs = [...el.querySelectorAll('svg')]
  for (const s of svgs) {
    const w = Number(s.getAttribute('width') ?? 0)
    if (w !== 15 && s.getAttribute('class') !== 'help-icon') return s as SVGSVGElement
  }
  return null
}

export async function downloadFigurePNG(figureEl: Element, filename: string): Promise<boolean> {
  const svg = primaryFigureSVG(figureEl)
  if (!svg) return false
  const vb = svg.viewBox?.baseVal
  const w = Math.max(200, Number(svg.getAttribute('width')) || vb?.width || 640)
  const h = Math.max(120, Number(svg.getAttribute('height')) || vb?.height || 320)
  const cloned = svg.cloneNode(true) as SVGSVGElement
  if (!cloned.getAttribute('xmlns')) cloned.setAttribute('xmlns', 'http://www.w3.org/2000/svg')
  const raw = new XMLSerializer().serializeToString(cloned)
  const dataUrl = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(raw)}`

  return new Promise(resolve => {
    const img = new Image()
    img.onload = () => {
      try {
        const canvas = document.createElement('canvas')
        const scale = 2
        canvas.width = w * scale
        canvas.height = h * scale
        const ctx = canvas.getContext('2d')
        if (!ctx) { resolve(false); return }
        ctx.scale(scale, scale)
        ctx.fillStyle = cssVar('--bg') || '#f4f1ea'
        ctx.fillRect(0, 0, w, h)
        ctx.drawImage(img, 0, 0, w, h)
        const trigger = (href: string) => {
          const a = document.createElement('a')
          a.href = href
          a.download = filename
          a.click()
          resolve(true)
        }
        if (typeof canvas.toBlob === 'function') {
          canvas.toBlob(blob => {
            if (!blob) { trigger(canvas.toDataURL('image/png')); return }
            const u = URL.createObjectURL(blob)
            trigger(u)
            setTimeout(() => URL.revokeObjectURL(u), 1000)
          }, 'image/png')
        } else {
          trigger(canvas.toDataURL('image/png'))
        }
      } catch {
        resolve(false)
      }
    }
    img.onerror = () => resolve(false)
    img.src = dataUrl
  })
}
