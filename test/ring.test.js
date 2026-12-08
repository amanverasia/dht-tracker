'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { angleToSlice, heightAt, ringBottomReserve, ringGeometry, RING_AMP, SLICES, sliceAngle } = require('../src/ring-math.js');
const { fromReport, fromRounds, sliceOf } = require('../src/ring-frame.js');
const { simulate } = require('../src/engine.js');
const scenarios = require('../src/scenarios.js');

test('Observatory slice angles wrap clockwise and interpolate through north', () => {
  for (const slice of [0, 90, 179, 180, 270, 359]) {
    assert.equal(angleToSlice(sliceAngle(slice)), slice);
  }
  assert.equal(angleToSlice(-Math.PI / 2 - .001), 359);
  const heights = new Float32Array(SLICES);
  heights[359] = 20;
  assert.equal(heightAt(heights, 359.5), 10);
});

test('the Observatory ring fits the desktop and mobile plotting areas', () => {
  for (const [width, height] of [[700, 625], [366, 345]]) {
    const { cx, cy, R } = ringGeometry(width, height, 0, -ringBottomReserve(width, height));
    const reach = R * (1 + RING_AMP);
    assert.ok(cx - reach >= 0 && cx + reach <= width);
    assert.ok(cy - reach - 14 >= 0 && cy + reach + 22 <= height);
  }
  const hosted = ringGeometry(666, 633, 0, -ringBottomReserve(666, 633), 1280);
  assert.equal(hosted.R, 633 * 0.3);
});

test('simulator builds bounded Observatory frames with ordered query outcomes', () => {
  const scenario = scenarios[1];
  const rounds = simulate(scenario);
  const frames = fromRounds(rounds, scenario.target);
  assert.deepEqual(frames, fromRounds(rounds, scenario.target));
  assert.equal(frames[0].trace.hops.length, 0);
  assert.equal(frames[0].trace.target, sliceOf(scenario.target));
  assert.ok(frames[0].slices.filter(value => value === 0).length > SLICES / 2);
  assert.ok(frames[0].chords.length > 0);
  assert.deepEqual(frames.at(-1).chords.slice(0, frames[0].chords.length), frames[0].chords);
  assert.equal(frames.at(-1).trace.hops.length, rounds.at(-1).queryCount);
  assert.deepEqual(frames.at(-1).trace.hops.filter(hop => !hop.ok), [{ slice: sliceOf(0xa4), ok: false }]);
  for (const frame of frames) {
    assert.equal(frame.slices.length, 360);
    assert.equal(Math.max(...frame.slices), 255);
    assert.ok(frame.slices.every(value => value >= 0 && value <= 255));
  }
});

test('live frames omit queries with unknown locations and keep the original query numbers', () => {
  const activity = Array(360).fill(0);
  activity[0] = 4;
  activity[180] = 2;
  const report = {
    target: '8000' + '0'.repeat(36),
    events: [{ status: 'reply', slice: 0 }, { status: 'timeout' }, { status: 'timeout', slice: 180 }],
    ring: { activity, chords: [{ a: 0, b: 180 }] },
  };
  const live = fromReport(report);
  assert.deepEqual(live.trace, { target: 180, hops: [
    { slice: 0, ok: true, queryNumber: 1 },
    { slice: 180, ok: false, queryNumber: 3 },
  ] });
  assert.equal(live.slices[0], 255);
  assert.equal(live.slices[42], 0);
  assert.deepEqual(live.chords, [{ a: 0, b: 180 }]);
  assert.throws(() => fromReport({ ...report, ring: undefined }), /did not provide live ring data/);
});
