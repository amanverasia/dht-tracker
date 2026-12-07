'use strict';

// Feed the Observatory renderer the same 360-slice input shape as its live
// crawler. The teaching lab supplies its own repeatable, synthetic activity.
const labRingFrame = (() => {
  const { SLICES } = typeof module === 'undefined' ? ringMath : require('./ring-math.js');

  // The original sliceOf maps the top 16 ID bits to 360 slices. An 8-bit
  // teaching ID is the high byte, so the low byte is zero.
  const sliceOf = id => Math.floor(id * SLICES / 256);

  let seed = 971;
  const background = Float32Array.from({ length: SLICES }, (_, slice) => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const uniform = seed / 4294967296;
    const offset = Math.abs(slice - 355);
    const distance = Math.min(offset, SLICES - offset);
    const hotspot = Math.max(0, 1 - distance / 9) * 38;
    return 2 + Math.round(uniform * uniform * 11 + hotspot);
  });

  function fromRounds(rounds, target) {
    const activity = background.slice();
    const hops = [];
    const chords = [];
    const ticks = [];
    return rounds.map(round => {
      for (const event of round.events) {
        const slice = sliceOf(event.id);
        hops.push({ slice, ok: event.type !== 'timeout' });
        activity[slice] += 1;
        for (const node of event.nodes ?? []) {
          const referral = sliceOf(node);
          chords.push({ a: slice, b: referral });
          activity[referral] += 1;
        }
        if (event.type === 'peers') ticks.push({ s: slice });
      }
      // The Observatory's aggregator scales its frame with log1p against
      // the busiest slice. The lab has no wall-clock collection interval.
      const scale = 255 / Math.log1p(Math.max(...activity));
      const slices = activity.map(count => Math.round(scale * Math.log1p(count)));
      return { slices, trace: { target: sliceOf(target), hops: hops.slice() }, chords: chords.slice(), ticks: ticks.slice() };
    });
  }

  return { fromRounds, sliceOf };
})();

if (typeof module !== 'undefined') module.exports = labRingFrame;
