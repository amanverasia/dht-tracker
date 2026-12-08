'use strict';

// Core Canvas paths from Estudely DHT Observatory, web/src/lenses/ring.ts at b2a74dc.
const observatoryRing = (() => {
  const { RING_AMP, SLICES, activityLabel, angleToSlice, ease, heightAt, pointAt, ringBottomReserve, ringGeometry, sliceAngle } = ringMath;
  const HOP_MS = 380;
  function hopsShown(trace, elapsedMs, still) {
    return still ? trace.hops.length : Math.max(0, Math.min(trace.hops.length, Math.floor(elapsedMs / HOP_MS) + 1))
  }
  function replayDone(trace, elapsedMs) {
    return elapsedMs >= trace.hops.length * HOP_MS + 900
  }

  function draw(ctx, viewport, frame, colors, reduced, time, replayTime, cursor) {
    const { cx, cy, R } = viewport;
    const maxAmp = R * RING_AMP;
    const { heights, trace, chords, ticks } = frame;
    const sec = time / 1000;

    // waves: filled band from the baseline outward
    const N = 720
    ctx.beginPath()
    for (let k = 0; k <= N; k++) {
      const frac = (k / N) * SLICES
      const v = heightAt(heights, frac) / 255
      const noise = reduced ? 0 : Math.sin(frac * 0.21 + sec * 1.3) * 0.5 + Math.sin(frac * 0.57 - sec * 2.1) * 0.5
      const amp = 2 + v * maxAmp + v * R * 0.04 * noise
      const [x, y] = pointAt(cx, cy, R + Math.max(1, amp), sliceAngle(frac - 0.5))
      if (k === 0) ctx.moveTo(x, y)
      else ctx.lineTo(x, y)
    }
    for (let k = N; k >= 0; k--) {
      const [x, y] = pointAt(cx, cy, R, sliceAngle((k / N) * SLICES - 0.5))
      ctx.lineTo(x, y)
    }
    ctx.fillStyle = colors.ink
    ctx.fill()
    ctx.beginPath()
    ctx.arc(cx, cy, R, 0, Math.PI * 2)
    ctx.strokeStyle = colors.ink
    ctx.lineWidth = 1.2
    ctx.stroke()

    for (const c of chords) chord(cx, cy, R, c, 0.23)
    for (const tk of ticks) tick(cx, cy, R, tk, 0.85, 12)
    ctx.globalAlpha = 1

    ctx.fillStyle = colors.muted
    ctx.font = '10px "IBM Plex Mono", monospace'
    ctx.textAlign = 'center'
    ctx.fillText('0x00…', cx, cy - R - maxAmp - 14)
    ctx.fillText('0x80…', cx, cy + R + maxAmp + 22)

    if (cursor >= 0) {
      const [x1, y1] = pointAt(cx, cy, R * 0.9, sliceAngle(cursor))
      const [x2, y2] = pointAt(cx, cy, R + maxAmp + 6, sliceAngle(cursor))
      ctx.strokeStyle = colors.rust
      ctx.lineWidth = 2
      ctx.beginPath()
      ctx.moveTo(x1, y1)
      ctx.lineTo(x2, y2)
      ctx.stroke()
    }

    drawReplay(cx, cy, R, { trace })

    function chord(cx, cy, R, c, alpha) {
      const [x1, y1] = pointAt(cx, cy, R, sliceAngle(c.a))
      const [x2, y2] = pointAt(cx, cy, R, sliceAngle(c.b))
      ctx.globalAlpha = alpha
      ctx.lineWidth = 0.7
      ctx.strokeStyle = colors.blue
      ctx.beginPath()
      ctx.moveTo(x1, y1)
      ctx.quadraticCurveTo(cx, cy, x2, y2)
      ctx.stroke()
    }
    function tick(cx, cy, R, tk, alpha, len) {
      const a = sliceAngle(tk.s)
      const [x1, y1] = pointAt(cx, cy, R - 2, a)
      const [x2, y2] = pointAt(cx, cy, R - len, a)
      ctx.globalAlpha = alpha
      ctx.lineWidth = 1.6
      ctx.strokeStyle = colors.rust
      ctx.beginPath()
      ctx.moveTo(x1, y1)
      ctx.lineTo(x2, y2)
      ctx.stroke()
    }

    // drawReplay draws a recent lookup, hop by hop (or all at once with reduced
    // motion): where each query landed on the ring, joined in order, converging
    // on the target slice. Only slice numbers are involved.
    function drawReplay(cx, cy, R, rp) {
      const elapsed = replayTime
      const shown = hopsShown(rp.trace, elapsed, reduced)
      const pts = rp.trace.hops.slice(0, shown).map(hop => pointAt(cx, cy, R, sliceAngle(hop.slice)))
      ctx.strokeStyle = colors.blue
      ctx.lineWidth = 1.6
      ctx.globalAlpha = 0.85
      for (let i = 1; i < pts.length; i++) {
        const a = pts[i - 1], b = pts[i]
        ctx.beginPath()
        ctx.moveTo(a[0], a[1])
        ctx.quadraticCurveTo(cx, cy, b[0], b[1])
        ctx.stroke()
      }
      ctx.font = '9px "IBM Plex Mono", monospace'
      ctx.textAlign = 'center'
      pts.forEach(([x, y], i) => {
        const hop = rp.trace.hops[i]
        ctx.beginPath()
        ctx.arc(x, y, 3.5, 0, Math.PI * 2)
        if (hop?.ok) { ctx.fillStyle = colors.blue; ctx.fill() } else { ctx.lineWidth = 1.2; ctx.stroke() }
        const [tx, ty] = pointAt(cx, cy, R - 14, sliceAngle(hop?.slice ?? 0))
        ctx.fillStyle = colors.ink
        ctx.fillText(String(hop?.queryNumber ?? i + 1), tx, ty + 3)
      })
      // The target: a ring in rust, pulsing once the path has arrived.
      const [tx, ty] = pointAt(cx, cy, R, sliceAngle(rp.trace.target))
      const pulse = reduced || replayDone(rp.trace, elapsed) ? 0 : 3 * Math.sin(elapsed / 160)
      ctx.strokeStyle = colors.rust
      ctx.lineWidth = 2
      ctx.beginPath()
      ctx.arc(tx, ty, 7 + pulse, 0, Math.PI * 2)
      ctx.stroke()
      ctx.globalAlpha = 1
    }

  }

  function mount(canvas, tooltip, announcement) {
    const ctx = canvas.getContext('2d');
    if (!ctx) return { setFrame() {}, refresh() {} };

    const motion = matchMedia('(prefers-reduced-motion: reduce)');
    const heights = new Float32Array(SLICES);
    let W = 0;
    let H = 0;
    let dpr = 1;
    let viewport;
    let data;
    let colors;
    let cursor = -1;
    let id;
    let replayTime = 0;

    function refresh() {
      const style = getComputedStyle(document.documentElement);
      colors = Object.fromEntries(['ink', 'blue', 'rust', 'muted'].map(name => [
        name, style.getPropertyValue('--' + name).trim(),
      ]));
      const bounds = canvas.getBoundingClientRect();
      W = bounds.width;
      H = bounds.height;
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      if (W && H) {
        canvas.width = Math.round(W * dpr);
        canvas.height = Math.round(H * dpr);
        // The lab lays out its controls and legend outside the canvas.
        viewport = ringGeometry(W, H, 0, -ringBottomReserve(W, H), document.documentElement.clientWidth);
      }
      schedule();
    }

    function schedule() {
      if (id === undefined && data && W && H && !document.hidden) {
        id = requestAnimationFrame(paint);
      }
    }

    function paint(time) {
      id = undefined;
      if (!data || !W || !H || document.hidden) return;
      if (motion.matches) heights.set(data.slices);
      else ease(heights, data.slices, 0.12);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, W, H);
      draw(ctx, viewport, { ...data, heights }, colors, motion.matches, time, time - replayTime, cursor);
      if (!motion.matches) schedule();
    }

    function setFrame(next) {
      if (data === next) return;
      const previous = data;
      data = next;
      if (!previous || previous.trace.target !== next.trace.target) heights.set(next.slices);
      const priorHops = previous?.trace.target === next.trace.target
        ? Math.min(previous.trace.hops.length, next.trace.hops.length) : 0;
      replayTime = performance.now() - Math.max(0, priorHops - 1) * HOP_MS;
      schedule();
    }

    function describe(slice) {
      return 'Slice ' + slice + ' of ' + SLICES + ' · ' + activityLabel(heights[slice]);
    }

    function showTip(slice, x, y) {
      tooltip.textContent = describe(slice);
      tooltip.hidden = false;
      const maxX = Math.max(8, window.innerWidth - tooltip.offsetWidth - 8);
      const maxY = Math.max(8, window.innerHeight - tooltip.offsetHeight - 8);
      tooltip.style.left = Math.min(maxX, Math.max(8, x + 9)) + 'px';
      tooltip.style.top = Math.min(maxY, Math.max(8, y + 9)) + 'px';
    }

    canvas.addEventListener('pointermove', event => {
      if (!viewport) return;
      const bounds = canvas.getBoundingClientRect();
      const x = event.clientX - bounds.left - viewport.cx;
      const y = event.clientY - bounds.top - viewport.cy;
      const distance = Math.hypot(x, y);
      if (distance < viewport.R * .85 || distance > viewport.R * 1.4) {
        tooltip.hidden = true;
        return;
      }
      showTip(angleToSlice(Math.atan2(y, x)), event.clientX, event.clientY);
    });
    canvas.addEventListener('pointerleave', () => { tooltip.hidden = true; });
    canvas.addEventListener('blur', () => { cursor = -1; tooltip.hidden = true; schedule(); });
    canvas.addEventListener('keydown', event => {
      if (!viewport || event.ctrlKey || event.altKey || event.metaKey) return;
      const steps = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1, PageUp: 10, PageDown: -10 };
      const step = steps[event.key];
      if (step) {
        if (cursor < 0) cursor = step > 0 ? 0 : SLICES - 1;
        else cursor = (cursor + step + SLICES) % SLICES;
      } else if (event.key === 'Home') cursor = 0;
      else if (event.key === 'End') cursor = SLICES - 1;
      else if (event.key === 'Escape') cursor = -1;
      else return;

      event.preventDefault();
      if (cursor < 0) {
        tooltip.hidden = true;
        announcement.textContent = '';
      } else {
        const { cx, cy, R } = viewport;
        const [x, y] = pointAt(cx, cy, R * 1.1, sliceAngle(cursor));
        const bounds = canvas.getBoundingClientRect();
        showTip(cursor, bounds.left + x, bounds.top + y);
        announcement.textContent = describe(cursor);
      }
      schedule();
    });

    new ResizeObserver(refresh).observe(canvas);
    motion.addEventListener('change', schedule);
    document.addEventListener('visibilitychange', schedule);
    refresh();
    document.fonts.ready.then(schedule);
    return { setFrame, refresh };
  }

  return { mount };
})();
