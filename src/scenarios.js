'use strict';

const dhtScenarios = (() => {
  const common = [
    [0x3a, { nodes: [0x82, 0xb1] }],
    [0x71, { nodes: [0x96, 0xcd] }],
    [0xb1, { nodes: [0xa1, 0xac] }],
    [0x82, { nodes: [0xa4, 0x96] }],
    [0xa1, { nodes: [0xa7] }],
    [0xac, { nodes: [0xa5] }],
    [0x96, { nodes: [] }],
    [0xcd, { nodes: [] }],
  ];

  function scenario(name, description, nearby) {
    return {
      name, description, target: 0xa6, seeds: [0x3a, 0x71],
      replies: new Map([...common, ...nearby]),
    };
  }

  return [
    scenario('Healthy lookup', 'Follow referrals from two seed nodes until nearby nodes return peers.', [
      [0xa4, { peers: ['Peer A', 'Peer B'] }],
      [0xa7, { peers: ['Peer B', 'Peer C'] }],
      [0xa5, { nodes: [] }],
    ]),
    scenario('Node timeout', 'A close candidate goes silent. Watch the shortlist adjust and the search continue.', [
      [0xa7, { nodes: [0xa5] }],
      [0xa5, { peers: ['Peer A'] }],
    ]),
    scenario('No peers found', 'Reach the closest known nodes and see how a lookup ends with an empty result.', [
      [0xa4, { nodes: [0xa5] }],
      [0xa5, { nodes: [] }],
      [0xa7, { nodes: [] }],
    ]),
  ];
})();

if (typeof module !== 'undefined') module.exports = dhtScenarios;
