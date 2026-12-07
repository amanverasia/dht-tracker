'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { simulate, xorDistance } = require('../src/engine.js');
const scenarios = require('../src/scenarios.js');

test('XOR distance gives a different ordering than numeric distance', () => {
  assert.equal(xorDistance(0xa7, 0xa6), 1);
  assert.equal(xorDistance(0xa4, 0xa6), 2);
  assert.equal(xorDistance(0xa5, 0xa6), 3);
  assert.ok(Math.abs(0xa5 - 0xa6) < Math.abs(0xa4 - 0xa6));
});

test('healthy lookup discovers referrals and deduplicates overlapping peer replies', () => {
  const rounds = simulate(scenarios[0]);
  assert.deepEqual(rounds[0].candidates.map(node => node.id), [0x3a, 0x71]);
  assert.deepEqual(rounds[1].events.map(event => event.type), ['referrals', 'referrals']);
  assert.deepEqual(rounds[2].events.map(event => event.id), [0xb1, 0x82]);
  assert.deepEqual(rounds.at(-1).peers, ['Peer A', 'Peer B', 'Peer C']);
  assert.equal(rounds.at(-1).queryCount, 9);
});

test('timed-out candidates are queried once and another node supplies peers', () => {
  const rounds = simulate(scenarios[1]);
  const attempts = rounds.flatMap(round => round.events);
  assert.deepEqual(attempts.filter(event => event.id === 0xa4), [{ id: 0xa4, type: 'timeout' }]);
  assert.equal(attempts.find(event => event.id === 0xa5)?.type, 'peers');
  assert.deepEqual(rounds.at(-1).peers, ['Peer A']);
});

test('an exhausted shortlist can finish with zero peers', () => {
  const rounds = simulate(scenarios[2]);
  assert.deepEqual(rounds.at(-1).peers, []);
  assert.equal(rounds.at(-1).candidates[0].status, 'referrals');
  assert.ok(rounds.slice(1).every(round => round.events.length > 0 && round.events.length <= 2));
});

test('cyclic and duplicate referrals terminate without re-querying nodes', () => {
  const rounds = simulate({
    target: 0,
    seeds: [0x20, 0x20],
    replies: new Map([[0x20, { nodes: [1, 1, 0x20] }], [1, { nodes: [0x20] }]]),
  });
  assert.equal(rounds.at(-1).queryCount, 2);
  assert.deepEqual(rounds.flatMap(round => round.events).map(event => event.id), [0x20, 1]);
});

test('a round snapshot is stable and repeat runs produce the same events', () => {
  const rounds = simulate(scenarios[0]);
  assert.equal(rounds[0].candidates.length, 2);
  assert.equal(rounds[0].queryCount, 0);
  assert.deepEqual(rounds, simulate(scenarios[0]));
});
