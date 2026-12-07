// Package wire defines every type the public API and live stream send.
// None of them can hold an IP address or port; TestNoAddressFields enforces it.
package wire

import (
	"encoding/json"
	"fmt"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

const (
	AdultCategory = "adult"
	MaskedName    = "Adult content"
)

// Mask hides the title of adult torrents.
func Mask(category, name string) (string, bool) {
	if category == AdultCategory {
		return MaskedName, true
	}
	return name, false
}

// MaskFor is Mask that also hides torrents on the operator's denylist.
func MaskFor(infohash, category, name string) (string, bool) {
	if denylist.LookupHex(infohash) != denylist.None {
		return MaskedName, true
	}
	return Mask(category, name)
}

type Funnel struct {
	Discovered int64 `json:"discovered"`
	Fetched    int64 `json:"fetched"`
	Failed     int64 `json:"failed"`
}

type KPI struct {
	NodesAlive       int     `json:"nodesAlive"`
	NodesSeen        int     `json:"nodesSeen48h"`
	TorrentsInWindow int     `json:"torrentsInWindow"`
	BytesIndexed     int64   `json:"bytesIndexed"`
	QueriesPerSec    float64 `json:"queriesPerSec"`
	ResponseRate     float64 `json:"responseRate"` // last 60 s
	Funnel           Funnel  `json:"funnel"`       // last 60 min
}

type Point struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

type Spark struct {
	Queries      []Point `json:"queries"`
	Discovered   []Point `json:"discovered"`
	ResponseRate []Point `json:"responseRate"`
}

// Ring: Slices are 360 intensities 0–255; Chords are [fromSlice, toSlice];
// Ticks are slices where infohashes were just discovered.
type Ring struct {
	Slices []int    `json:"slices"`
	Chords [][2]int `json:"chords"`
	Ticks  []int    `json:"ticks"`
}

type GraphNode struct {
	ID      string `json:"id"` // 8 hex chars identifying the node in the graph
	Angle   int    `json:"angle"`
	Country string `json:"country"`
	ASOrg   string `json:"asOrg"`
	Client  string `json:"client"`
	Hosting bool   `json:"hosting,omitempty"`
}

// Graph goes out packed (see MarshalJSON): thousands of nodes share a few
// hundred AS organisations and clients, so each string is sent once per frame.
type Graph struct {
	Nodes   []GraphNode
	Edges   [][2]string
	Expired []string
}

// packedGraph is Graph's JSON form. Each node is [id, angle, country,
// orgIndex, clientIndex], the indexes pointing into Orgs and Clients. An edge
// endpoint is the index of a node in this frame's Nodes, or the node's id
// when it was sent in an earlier frame.
type packedGraph struct {
	Nodes   [][5]any `json:"nodes"`
	Orgs    []string `json:"orgs"`
	Clients []string `json:"clients"`
	Edges   [][2]any `json:"edges"`
	Expired []string `json:"expired,omitempty"`
	Hosting []int    `json:"hosting,omitempty"`
}

func (g Graph) MarshalJSON() ([]byte, error) {
	p := packedGraph{Nodes: make([][5]any, len(g.Nodes)), Orgs: []string{}, Clients: []string{},
		Edges: make([][2]any, len(g.Edges)), Expired: g.Expired}
	orgs, clients := map[string]int{}, map[string]int{}
	index := func(m map[string]int, tab *[]string, s string) int {
		i, ok := m[s]
		if !ok {
			i = len(*tab)
			m[s] = i
			*tab = append(*tab, s)
		}
		return i
	}
	anyHosting := false
	for i, n := range g.Nodes {
		p.Nodes[i] = [5]any{n.ID, n.Angle, n.Country, index(orgs, &p.Orgs, n.ASOrg), index(clients, &p.Clients, n.Client)}
		if n.Hosting {
			anyHosting = true
		}
	}
	if anyHosting {
		p.Hosting = make([]int, len(g.Nodes))
		for i, n := range g.Nodes {
			if n.Hosting {
				p.Hosting[i] = 1
			}
		}
	}
	pos := make(map[string]int, len(g.Nodes))
	for i, n := range g.Nodes {
		if _, dup := pos[n.ID]; !dup {
			pos[n.ID] = i
		}
	}
	end := func(id string) any {
		if i, ok := pos[id]; ok {
			return i
		}
		return id
	}
	for i, e := range g.Edges {
		p.Edges[i] = [2]any{end(e[0]), end(e[1])}
	}
	return json.Marshal(p)
}

func (g *Graph) UnmarshalJSON(b []byte) error {
	var p struct {
		Nodes   [][5]json.RawMessage `json:"nodes"`
		Orgs    []string             `json:"orgs"`
		Clients []string             `json:"clients"`
		Edges   [][2]json.RawMessage `json:"edges"`
		Expired []string             `json:"expired"`
		Hosting []int                `json:"hosting"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*g = Graph{Expired: p.Expired}
	if p.Nodes != nil {
		g.Nodes = make([]GraphNode, len(p.Nodes))
	}
	for i, raw := range p.Nodes {
		var n GraphNode
		var org, client int
		for j, dst := range []any{&n.ID, &n.Angle, &n.Country, &org, &client} {
			if err := json.Unmarshal(raw[j], dst); err != nil {
				return fmt.Errorf("graph node %d: %w", i, err)
			}
		}
		if org < 0 || org >= len(p.Orgs) || client < 0 || client >= len(p.Clients) {
			return fmt.Errorf("graph node %d: table index out of range", i)
		}
		n.ASOrg, n.Client = p.Orgs[org], p.Clients[client]
		if len(p.Hosting) == len(g.Nodes) && p.Hosting[i] != 0 {
			n.Hosting = true
		}
		g.Nodes[i] = n
	}
	if p.Edges != nil {
		g.Edges = make([][2]string, len(p.Edges))
	}
	for i, e := range p.Edges {
		for j, raw := range e {
			var idx int
			if err := json.Unmarshal(raw, &idx); err == nil {
				if idx < 0 || idx >= len(g.Nodes) {
					return fmt.Errorf("graph edge %d: node index out of range", i)
				}
				g.Edges[i][j] = g.Nodes[idx].ID
			} else if err := json.Unmarshal(raw, &g.Edges[i][j]); err != nil {
				return fmt.Errorf("graph edge %d: %w", i, err)
			}
		}
	}
	return nil
}

type FeedItem struct {
	Infohash string `json:"infohash"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Files    int    `json:"files"`
	Category string `json:"category"`
	Seeders  int    `json:"seeders"`
	Leechers int    `json:"leechers"`
	Scraped  bool   `json:"scraped"` // false: swarm size unknown, not zero
	At       int64  `json:"at"`
	Masked   bool   `json:"masked,omitempty"`
}

// Frame is one live-stream message. Type "state" carries everything; type
// "delta" carries only what changed in the last second.
type Frame struct {
	Type         string     `json:"type"`
	At           int64      `json:"at"`
	KPI          KPI        `json:"kpi"`
	Spark        Spark      `json:"spark"`
	Ring         Ring       `json:"ring"`
	Graph        Graph      `json:"graph"`
	Feed         []FeedItem `json:"feed"`
	FeedRevision uint64     `json:"feedRevision,omitempty"` // changed protection; delta feed replaces the current list
	Lite         bool       `json:"lite,omitempty"`         // state without the graph, for polling viewers
}

type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type Torrent struct {
	Infohash  string `json:"infohash"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Files     int    `json:"files"`
	Category  string `json:"category"`
	Seeders   int    `json:"seeders"`
	Leechers  int    `json:"leechers"`
	Scraped   bool   `json:"scraped"` // false: swarm size unknown, not zero
	FirstSeen int64  `json:"firstSeen"`
	LastSeen  int64  `json:"lastSeen"`
	Masked    bool   `json:"masked,omitempty"`
	FileList  []File `json:"fileList,omitempty"`
}

type Bucket struct {
	Key   string  `json:"key"`
	Label string  `json:"label,omitempty"`
	Count int64   `json:"count"`
	Lat   float64 `json:"lat,omitempty"`
	Lon   float64 `json:"lon,omitempty"`
}

type Snapshot struct {
	At         int64    `json:"at"`
	Countries  []Bucket `json:"countries"`
	Cities     []Bucket `json:"cities"`
	ASNs       []Bucket `json:"asns"`
	Clients    []Bucket `json:"clients"`
	Hosting    []Bucket `json:"hosting"`
	Lifetime   []Bucket `json:"lifetime"`
	Latency    []Bucket `json:"latency"`
	Categories []Bucket `json:"categories"`
	Extensions []Bucket `json:"extensions"`
	Sizes      []Bucket `json:"sizes"`
	FileCounts []Bucket `json:"fileCounts"`
	Swarms     []Bucket `json:"swarms"`
	Words      []Bucket `json:"words"`
	Scripts    []Bucket `json:"scripts,omitempty"`
}

type Series struct {
	Metric string  `json:"metric"`
	Points []Point `json:"points"`
}

func FromTorrent(t store.Torrent, withFiles bool) Torrent {
	// Rows stored before lengths were capped can hold huge names and paths.
	name, masked := MaskFor(t.Infohash.String(), t.Category, metadata.Truncate(t.Name, metadata.MaxNameRunes))
	out := Torrent{
		Infohash: t.Infohash.String(), Name: name, Size: t.Size, Files: t.FileCount, Category: t.Category,
		Seeders: t.Seeders, Leechers: t.Leechers, Scraped: !t.ScrapedAt.IsZero(), FirstSeen: t.FirstSeen.Unix(), LastSeen: t.LastSeen.Unix(), Masked: masked,
	}
	if withFiles && !masked {
		for _, f := range t.Files {
			out.FileList = append(out.FileList, File{Path: metadata.Truncate(f.Path, metadata.MaxPathRunes), Size: f.Size})
		}
	}
	return out
}
