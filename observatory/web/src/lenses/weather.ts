import type { Keyspace, SliceAnomaly } from '../types'

export interface WeatherSummary {
  hasData: boolean
  isUniform: boolean
  headline: string
  pillText: string
  topSlice?: number
  anomalies: SliceAnomaly[]
}

// summarizeWeather condenses keyspace density skew and hosting anomalies into a
// concise status pill and tooltip/banner sentence.
export function summarizeWeather(ks: Keyspace | undefined): WeatherSummary {
  if (!ks) {
    return { hasData: false, isUniform: true, headline: 'No keyspace telemetry yet.', pillText: 'Keyspace: waiting', anomalies: [] }
  }
  const anomalies = ks.anomalies ?? []
  const top = anomalies[0]
  if (top) {
    const extra: string[] = []
    if (top.hostingPct >= 45) extra.push(`${Math.round(top.hostingPct)}% hosting`)
    if (top.bep42Pct <= 50) extra.push(`${Math.round(100 - top.bep42Pct)}% non-BEP42`)
    const reason = extra.length ? ` · ${extra.join(', ')}` : ''
    return {
      hasData: true,
      isUniform: false,
      headline: ks.weather || `Keyspace hot zone around slice ${top.slice} (${top.zScore.toFixed(1)}σ above mean${reason}).`,
      pillText: `Weather: slice ${top.slice} · ${top.zScore.toFixed(1)}σ${reason}`,
      topSlice: top.slice,
      anomalies,
    }
  }
  const hot = ks.hotSlices ?? []
  if (hot.length > 0 && (ks.skewScore ?? 0) >= 8) {
    return {
      hasData: true,
      isUniform: false,
      headline: ks.weather || `${hot.length} elevated slice(s) detected (skew ${ks.skewScore ?? 0}/100).`,
      pillText: `Weather: skew ${ks.skewScore ?? 0}/100 · slice ${hot[0]}`,
      topSlice: hot[0],
      anomalies,
    }
  }
  return {
    hasData: true,
    isUniform: true,
    headline: ks.weather || `Uniform keyspace (skew ${ks.skewScore ?? 0}/100, CV ${((ks.cv ?? 0) * 100).toFixed(1)}%).`,
    pillText: `Weather: uniform (${ks.skewScore ?? 0}/100)`,
    anomalies,
  }
}
