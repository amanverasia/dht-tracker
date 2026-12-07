// Pure astronomical subsolar position and day/night terminator geometry
// for world maps (no external geo math dependencies required).

const RAD = Math.PI / 180
const DEG = 180 / Math.PI
const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v))
const normDeg = (deg: number) => ((deg % 360) + 360) % 360
const wrapLon = (deg: number) => ((deg % 360) + 540) % 360 - 180

export interface GeoCoord {
  lat: number
  lon: number
}

// subsolarPoint returns the latitude and longitude where the Sun is directly
// overhead at the given Unix timestamp (seconds).
export function subsolarPoint(unixSec: number): GeoCoord {
  // Days since J2000.0 (2000-01-01 12:00:00 UTC = 946728000).
  const days = unixSec / 86400 - 10957.5
  const meanLon = normDeg(280.46 + 0.9856474 * days)
  const g = normDeg(357.528 + 0.9856003 * days) * RAD
  const eclipticLon = (meanLon + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g)) * RAD
  const obliquity = (23.439 - 0.0000004 * days) * RAD

  const sinDec = Math.sin(obliquity) * Math.sin(eclipticLon)
  const lat = Math.asin(clamp(sinDec, -1, 1)) * DEG

  const raDeg = Math.atan2(Math.cos(obliquity) * Math.sin(eclipticLon), Math.cos(eclipticLon)) * DEG
  const gmstDeg = 280.46061837 + 360.98564736629 * days
  const lon = wrapLon(raDeg - gmstDeg)
  return { lat, lon }
}

// sphericalCircle generates [lon, lat] points around (centerLon, centerLat) at
// angular distance radiusDeg. Azimuth decreases clockwise (2π -> 0) so d3-geo
// treats the enclosed spherical cap as the interior rather than its complement.
export function sphericalCircle(centerLon: number, centerLat: number, radiusDeg: number, stepDeg = 3): [number, number][] {
  const phi0 = centerLat * RAD
  const lam0 = centerLon * RAD
  const r = radiusDeg * RAD
  const sinR = Math.sin(r)
  const cosR = Math.cos(r)
  const sinPhi0 = Math.sin(phi0)
  const cosPhi0 = Math.cos(phi0)
  const sinLam0 = Math.sin(lam0)
  const cosLam0 = Math.cos(lam0)

  const ring: [number, number][] = []
  const steps = Math.max(12, Math.round(360 / stepDeg))
  for (let i = 0; i <= steps; i++) {
    // Clockwise from outside the sphere so the cap < 2π sr is enclosed by d3-geo.
    const theta = (-i / steps) * Math.PI * 2
    const x = sinR * Math.cos(theta)
    const y = sinR * Math.sin(theta)
    const z = cosR

    const x1 = x * sinPhi0 + z * cosPhi0
    const y1 = y
    const z1 = -x * cosPhi0 + z * sinPhi0

    const x2 = x1 * cosLam0 - y1 * sinLam0
    const y2 = x1 * sinLam0 + y1 * cosLam0
    const z2 = z1

    const lat = Math.asin(clamp(z2, -1, 1)) * DEG
    const lon = Math.atan2(y2, x2) * DEG
    ring.push([lon, lat])
  }
  const first = ring[0]
  if (ring.length > 1 && first) ring[ring.length - 1] = first
  return ring
}

// nightPolygon returns a GeoJSON Feature covering the Earth's night hemisphere.
export function nightPolygon(unixSec: number, stepDeg = 3) {
  const sun = subsolarPoint(unixSec)
  const antiLon = wrapLon(sun.lon + 180)
  const antiLat = -sun.lat
  return {
    type: 'FeatureCollection' as const,
    features: [{
      type: 'Feature' as const,
      properties: { kind: 'night' },
      geometry: {
        type: 'Polygon' as const,
        // Slightly under 90° so the night cap has area < 2π steradians and
        // stays unambiguous for d3-geo spherical rendering across the dateline.
        coordinates: [sphericalCircle(antiLon, antiLat, 89.85, stepDeg)],
      },
    }],
  }
}

// terminatorLine returns the great-circle solar twilight boundary as a Polygon
// stroke target (no fill) at exact 90° angular distance from subsolarPoint.
export function terminatorLine(unixSec: number, stepDeg = 3) {
  const sun = subsolarPoint(unixSec)
  const antiLon = wrapLon(sun.lon + 180)
  const antiLat = -sun.lat
  return {
    type: 'FeatureCollection' as const,
    features: [{
      type: 'Feature' as const,
      properties: { kind: 'terminator' },
      geometry: {
        type: 'LineString' as const,
        coordinates: sphericalCircle(antiLon, antiLat, 90, stepDeg),
      },
    }],
  }
}

export function solarCaption(unixSec: number): string {
  const { lat, lon } = subsolarPoint(unixSec)
  const ns = `${Math.abs(lat).toFixed(1)}°${lat >= 0 ? 'N' : 'S'}`
  const ew = `${Math.abs(lon).toFixed(1)}°${lon >= 0 ? 'E' : 'W'}`
  return `Solar terminator shown · Sun overhead near ${ns}, ${ew}.`
}
