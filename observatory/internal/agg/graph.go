package agg

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sort"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// pubID is the 8-hex-char name a node goes by in the public graph: a keyed
// hash of its ID. The ID's own leading bytes would not do: for BEP 42 nodes
// the first 21 bits are a checksum of the node's IP address, which with the
// published AS and country narrows it to very few addresses. The key is
// random per process and never leaves memory.
func (g *graph) pubID(id krpc.ID) string {
	m := hmac.New(sha256.New, g.key[:])
	m.Write(id[:])
	return hex.EncodeToString(m.Sum(nil)[:4])
}

// angleWidth quantises a node's published angle. The ID's top
// 16 bits are, for BEP 42 nodes, bits of a checksum of the node's IP address,
// and the full 360-way slice would carry about 8.5 of them. A 6-degree bucket
// keeps under 6 bits; the position inside it is a keyed hash of the ID, so it
// is stable for the node but says nothing more about the ID.
const angleWidth = 6

// pubAngle is the angle the public graph shows for id, in [0, Slices).
func (g *graph) pubAngle(id krpc.ID) int {
	m := hmac.New(sha256.New, g.key[:])
	m.Write([]byte("angle"))
	m.Write(id[:])
	jitter := int(m.Sum(nil)[0]) % angleWidth
	return Slice(id)/angleWidth*angleWidth + jitter
}

type gnode struct {
	last int64
	info wire.GraphNode
}

// edgesPerNode bounds the edge count relative to the node cap.
const edgesPerNode = 4

// stateEdgesPerNode bounds the edges in a state frame, which every new
// viewer downloads, relative to the nodes it carries. Deltas fill in the rest.
const stateEdgesPerNode = 2

// graph is the sliding window of "A told us about B" referrals. Edges carry
// the time they were last reported and expire on their own.
type graph struct {
	nodes       map[krpc.ID]*gnode
	edges       map[[2]krpc.ID]int64
	addedNodes  []wire.GraphNode
	addedEdges  [][2]string
	addsThisSec int
	key         [32]byte
}

func newGraph() *graph {
	g := &graph{nodes: map[krpc.ID]*gnode{}, edges: map[[2]krpc.ID]int64{}}
	if _, err := rand.Read(g.key[:]); err != nil {
		panic("agg: no randomness for the graph key: " + err.Error())
	}
	return g
}

func (g *graph) admit(id krpc.ID, describe func(krpc.ID) wire.GraphNode, now int64, maxNodes, perSec int) bool {
	if n, ok := g.nodes[id]; ok {
		n.last = now
		return true
	}
	if len(g.nodes) >= maxNodes || g.addsThisSec >= perSec {
		return false
	}
	info := describe(id)
	info.ID = g.pubID(id)
	info.Angle = g.pubAngle(id)
	g.nodes[id] = &gnode{last: now, info: info}
	g.addedNodes = append(g.addedNodes, info)
	g.addsThisSec++
	return true
}

func (g *graph) link(from, to krpc.ID, describe func(krpc.ID) wire.GraphNode, now int64, maxNodes, perSec int) {
	if from == to || !g.admit(from, describe, now, maxNodes, perSec) || !g.admit(to, describe, now, maxNodes, perSec) {
		return
	}
	k := [2]krpc.ID{from, to}
	if _, ok := g.edges[k]; ok {
		g.edges[k] = now
		return
	}
	if len(g.edges) >= edgesPerNode*maxNodes {
		return
	}
	g.edges[k] = now
	g.addedEdges = append(g.addedEdges, [2]string{g.nodes[from].info.ID, g.nodes[to].info.ID})
}

// expire removes nodes not seen since cutoff, edges not reported since
// cutoff and edges touching removed nodes.
func (g *graph) expire(cutoff int64) []string {
	var gone []string
	dead := map[krpc.ID]bool{}
	for id, n := range g.nodes {
		if n.last < cutoff {
			delete(g.nodes, id)
			dead[id] = true
			gone = append(gone, n.info.ID)
		}
	}
	for k, last := range g.edges {
		if last < cutoff || dead[k[0]] || dead[k[1]] {
			delete(g.edges, k)
		}
	}
	return gone
}

// delta returns and clears this second's additions.
func (g *graph) delta(expired []string) wire.Graph {
	out := wire.Graph{Nodes: g.addedNodes, Edges: g.addedEdges, Expired: expired}
	if out.Nodes == nil {
		out.Nodes = []wire.GraphNode{}
	}
	if out.Edges == nil {
		out.Edges = [][2]string{}
	}
	g.addedNodes, g.addedEdges, g.addsThisSec = nil, nil, 0
	return out
}

// full returns the limit most recently seen nodes and the edges among them.
func (g *graph) full(limit int) wire.Graph {
	type kv struct {
		id krpc.ID
		n  *gnode
	}
	all := make([]kv, 0, len(g.nodes))
	for id, n := range g.nodes {
		all = append(all, kv{id, n})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n.last > all[j].n.last })
	if len(all) > limit {
		all = all[:limit]
	}
	keep := make(map[krpc.ID]bool, len(all))
	out := wire.Graph{Nodes: make([]wire.GraphNode, 0, len(all)), Edges: [][2]string{}}
	for _, x := range all {
		keep[x.id] = true
		out.Nodes = append(out.Nodes, x.n.info)
	}
	type ek struct {
		k    [2]krpc.ID
		last int64
	}
	var es []ek
	for k, last := range g.edges {
		if keep[k[0]] && keep[k[1]] {
			es = append(es, ek{k, last})
		}
	}
	// Keep the most recently reported edges.
	sort.Slice(es, func(i, j int) bool { return es[i].last > es[j].last })
	if maxE := stateEdgesPerNode * len(all); len(es) > maxE {
		es = es[:maxE]
	}
	for _, e := range es {
		out.Edges = append(out.Edges, [2]string{g.nodes[e.k[0]].info.ID, g.nodes[e.k[1]].info.ID})
	}
	return out
}
