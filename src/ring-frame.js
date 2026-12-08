'use strict';

// Feed the Observatory renderer the same 360-slice input shape as its live
// crawler. The teaching lab supplies its own repeatable, synthetic activity.
const labRingFrame = (() => {
  const { SLICES } = typeof module === 'undefined' ? ringMath : require('./ring-math.js');

  // The original sliceOf maps the top 16 ID bits to 360 slices. An 8-bit
  // teaching ID is the high byte, so the low byte is zero.
  const sliceOf = id => Math.floor(id * SLICES / 256);

  // Simulate a short crawl window: most slices are quiet and a few active
  // regions send referrals across the keyspace. Keep this backdrop stable
  // while the foreground lookup advances from round to round.
  let seed = 971;
  function random() {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return seed / 4294967296;
  }
  const background = Float32Array.from({ length: SLICES }, () => random() < 0.16 ? 1 : 0);
  const backgroundChords = [];
  const backgroundTicks = [];
  for (const center of [345, 22, 67, 102, 158, 246, 279]) {
    for (let i = 0; i < 7; i++) {
      const a = (center + Math.floor(random() * 20) - 10 + SLICES) % SLICES;
      const b = Math.floor(random() * SLICES);
      background[a] += Math.round(110 * random() ** 6);
      background[b] += 1;
      backgroundChords.push({ a, b });
      if (i % 3 === 0) backgroundTicks.push({ s: a });
    }
  }

  function scaleActivity(activity) {
    const peak = Math.log1p(Math.max(...activity));
    return Float32Array.from(activity, count => peak ? Math.round(255 * Math.log1p(count) / peak) : 0);
  }

  function fromReport(report) {
    const isSlice = value => Number.isInteger(value) && value >= 0 && value < SLICES;
    const ring = report.ring;
    if (!ring || !Array.isArray(ring.activity) || ring.activity.length !== SLICES ||
        !ring.activity.every(count => Number.isSafeInteger(count) && count >= 0) ||
        !Array.isArray(ring.chords) || ring.chords.length > 128 ||
        !ring.chords.every(chord => chord && isSlice(chord.a) && isSlice(chord.b))) {
      throw new Error('This collector did not provide live ring data. Update it to the latest release.');
    }
    return {
      slices: scaleActivity(ring.activity),
      trace: {
        target: Math.floor(parseInt(report.target.slice(0, 4), 16) * SLICES / 65536),
        hops: report.events.map((event, index) => ({
          slice: event.slice,
          ok: event.status === 'reply',
          queryNumber: index + 1,
        })).filter(hop => isSlice(hop.slice)),
      },
      chords: ring.chords,
      ticks: ring.chords.map(({ b }) => ({ s: b })),
    };
  }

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
      const slices = scaleActivity(activity);
      return {
        slices,
        trace: { target: sliceOf(target), hops: hops.slice() },
        chords: [...backgroundChords, ...chords],
        ticks: [...backgroundTicks, ...ticks],
      };
    });
  }

  return { fromReport, fromRounds, sliceOf };
})();

if (typeof module !== 'undefined') module.exports = labRingFrame;
