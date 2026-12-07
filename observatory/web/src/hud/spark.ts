// sparkPath returns an SVG path for values scaled into w×h (y grows downward),
// or '' when there are fewer than 2 points.
export function sparkPath(values: number[], w: number, h: number): string {
  if (values.length < 2) return ''
  const lo = Math.min(...values)
  const hi = Math.max(...values)
  const span = hi - lo
  return values.map((v, i) => {
    const x = (i / (values.length - 1)) * w
    const y = span === 0 ? h / 2 : h - ((v - lo) / span) * h
    return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
  }).join('')
}
