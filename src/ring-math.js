'use strict';

// Estudely DHT Observatory, web/src/lenses/ring-math.ts at b2a74dc.
const ringMath = (() => {
  const SLICES = 360
  const TAU = Math.PI * 2

  // sliceAngle returns slice s's centre angle; slice 0 is at 12 o'clock and the
  // keyspace runs clockwise (canvas y grows downward).
  function sliceAngle(s) {
    return -Math.PI / 2 + ((s + 0.5) / SLICES) * TAU
  }

  function angleToSlice(a) {
    let x = (a + Math.PI / 2) / TAU
    x -= Math.floor(x)
    return Math.min(SLICES - 1, Math.floor(x * SLICES))
  }

  function ease(cur, target, k) {
    for (let i = 0; i < cur.length; i++) { const c = cur[i] ?? 0; cur[i] = c + ((target[i] ?? 0) - c) * k }
  }

  function heightAt(h, frac) {
    const i = Math.floor(frac)
    const t = frac - i
    const a = h[((i % SLICES) + SLICES) % SLICES] ?? 0
    const b = h[(((i + 1) % SLICES) + SLICES) % SLICES] ?? 0
    return a + (b - a) * t
  }

  function pointAt(cx, cy, r, angle) {
    return [cx + Math.cos(angle) * r, cy + Math.sin(angle) * r]
  }

  // activityLabel describes a slice's 0–255 intensity, which the server scales
  // (log) against the busiest slice of the moment.
  function activityLabel(v) {
    const p = Math.round((v / 255) * 100)
    return p <= 0 ? 'no activity' : `activity ${p}% of the busiest slice`
  }

  // Ring layout. Waves reach RING_AMP·R beyond the ring at full activity; the
  // 0x00 label's top sits LABEL_ABOVE px above that, the 0x80 label's bottom
  // LABEL_BELOW px below it (see the fillText calls in ring.ts).
  const RING_AMP = 0.28
  const LABEL_ABOVE = 24
  const LABEL_BELOW = 26

  // ringBottomReserve is the strip kept free at the bottom: the sheet bar and
  // footer in the sheet layout (up to 1024 px, see styles.css), the footer
  // otherwise.
  // On a short landscape screen (under 480 px tall, a phone on its side) the
  // strip shrinks, so the ring keeps room.
  function ringBottomReserve(W, H = Infinity) {
    if (H < 480) return W <= 1024 ? 48 : 24
    return W <= 1024 ? 88 : 24
  }

  // ringGeometry centres the ring in the band between the top bar's bottom
  // edge (top) and the bottom reserve, shrinking it when the waves and labels
  // would not fit, so the 0x00 label is never under the top bar.
  function ringGeometry(W, H, top, safeBottom = 0, layoutWidth = W) {
    const bottom = H - ringBottomReserve(W, H) - safeBottom
    const k = 1 + RING_AMP
    const base = Math.min(W, H) * (layoutWidth <= 1024 ? 0.36 : 0.3)
    const fitV = (bottom - top - LABEL_ABOVE - LABEL_BELOW) / (2 * k)
    const fitW = (W / 2 - 8) / k
    const R = Math.max(20, Math.min(base, fitV, fitW))
    return { cx: W / 2, cy: (top + LABEL_ABOVE + bottom - LABEL_BELOW) / 2, R }
  }

  return { SLICES, RING_AMP, activityLabel, angleToSlice, ease, heightAt, pointAt, ringBottomReserve, ringGeometry, sliceAngle };
})();

if (typeof module !== 'undefined') module.exports = ringMath;
