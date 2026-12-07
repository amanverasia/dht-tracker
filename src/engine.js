'use strict';

const dhtEngine = (() => {
  const xorDistance = (left, right) => left ^ right;

  function simulate({ seeds, replies, target }, { parallel = 2, shortlist = 4 } = {}) {
    const known = new Set(seeds);
    const queried = new Map();
    const peers = new Set();
    const rounds = [];

    function rank() {
      return [...known].sort((a, b) => xorDistance(a, target) - xorDistance(b, target));
    }

    function capture(events) {
      const candidates = rank().map(id => ({
        id,
        distance: xorDistance(id, target),
        status: queried.get(id) ?? 'queued',
      }));
      rounds.push({ events, candidates, peers: [...peers], queryCount: queried.size });
    }

    capture([]);
    for (;;) {
      const batch = rank()
        .filter(id => queried.get(id) !== 'timeout')
        .slice(0, shortlist)
        .filter(id => !queried.has(id))
        .slice(0, parallel);
      if (!batch.length) break;

      const events = batch.map(id => {
        const reply = replies.get(id);
        if (!reply) {
          queried.set(id, 'timeout');
          return { id, type: 'timeout' };
        }
        if (reply.peers) {
          queried.set(id, 'peers');
          for (const peer of reply.peers) peers.add(peer);
          return { id, type: 'peers', peers: reply.peers };
        }
        queried.set(id, 'referrals');
        const discovered = [];
        for (const node of reply.nodes) {
          if (!known.has(node)) {
            known.add(node);
            discovered.push(node);
          }
        }
        return { id, type: 'referrals', nodes: discovered };
      });
      capture(events);
    }
    return rounds;
  }

  return { simulate, xorDistance };
})();

if (typeof module !== 'undefined') module.exports = dhtEngine;
