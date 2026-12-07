package agg

import (
	"bufio"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
)

// The node snapshot is a magic string, a gob header with the geo and client
// tables, then one fixed-size record per node: key, first, last, geo index,
// client index, flags. It holds no node IDs (only their hashes) and no
// addresses.
const nodesMagic = "dhtviz-nodes\x01"

const nodeRecSize = 8 + 8 + 8 + 4 + 2 + 1

type nodesHeader struct {
	Geo     []geo.Info
	Clients []string
	N       int
}

// SaveNodes writes the node table to w. It must run on the Run goroutine.
func (a *Aggregator) SaveNodes(w io.Writer) error {
	bw := bufio.NewWriterSize(w, 1<<16)
	if _, err := bw.WriteString(nodesMagic); err != nil {
		return err
	}
	if err := gob.NewEncoder(bw).Encode(nodesHeader{Geo: a.geoTab, Clients: a.clientTab, N: len(a.nodes)}); err != nil {
		return err
	}
	var rec [nodeRecSize]byte
	for i := range a.nodes {
		n := &a.nodes[i]
		binary.LittleEndian.PutUint64(rec[0:], uint64(n.key))
		binary.LittleEndian.PutUint64(rec[8:], uint64(n.first))
		binary.LittleEndian.PutUint64(rec[16:], uint64(n.last))
		binary.LittleEndian.PutUint32(rec[24:], n.geo)
		binary.LittleEndian.PutUint16(rec[28:], n.client)
		rec[30] = 0
		if n.hasBEP51() {
			rec[30] |= 1
		}
		if n.hasBEP42() {
			rec[30] |= 2
		}
		if _, err := bw.Write(rec[:]); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// LoadNodes adds the nodes saved by SaveNodes, dropping those not seen within
// NodeTTL of now. Nothing is added unless the whole snapshot reads cleanly.
// It must run on the Run goroutine.
func (a *Aggregator) LoadNodes(r io.Reader, now time.Time) error {
	br := bufio.NewReaderSize(r, 1<<16)
	magic := make([]byte, len(nodesMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != nodesMagic {
		return errors.New("agg: not a node snapshot")
	}
	var h nodesHeader
	if err := gob.NewDecoder(br).Decode(&h); err != nil {
		return fmt.Errorf("agg: node snapshot header: %w", err)
	}
	if h.N < 0 || len(h.Clients) > 65536 {
		return errors.New("agg: node snapshot header out of range")
	}
	cutoff := now.Add(-a.cfg.NodeTTL).Unix()
	room := max(0, a.cfg.NodeMax-len(a.nodes))
	loaded := make(map[nodeKey]struct{}, min(h.N, room))
	var rec [nodeRecSize]byte
	var keep []nodeState // geo and client still hold the snapshot's indexes
	for i := 0; i < h.N; i++ {
		if _, err := io.ReadFull(br, rec[:]); err != nil {
			return fmt.Errorf("agg: node snapshot truncated: %w", err)
		}
		n := nodeState{
			key:   nodeKey(binary.LittleEndian.Uint64(rec[0:])),
			first: int64(binary.LittleEndian.Uint64(rec[8:])),
			last:  int64(binary.LittleEndian.Uint64(rec[16:])),
			sb:    sliceUnknown, // slices are not saved; touch() fills it in
		}
		if rec[30]&1 != 0 {
			n.setBEP51()
		}
		if rec[30]&2 != 0 {
			n.setBEP42()
		}
		n.geo, n.client = binary.LittleEndian.Uint32(rec[24:]), binary.LittleEndian.Uint16(rec[28:])
		if int(n.geo) >= len(h.Geo) || int(n.client) >= len(h.Clients) {
			return errors.New("agg: node snapshot index out of range")
		}
		_, have := a.nodeIdx[n.key]
		_, dup := loaded[n.key]
		if n.last < cutoff || len(loaded) >= room || have || dup {
			continue
		}
		loaded[n.key] = struct{}{}
		keep = append(keep, n)
	}
	// Indexes are per process, so map the saved tables onto this one's.
	geos := make([]uint32, len(h.Geo))
	for i, g := range h.Geo {
		geos[i] = a.internGeo(g)
	}
	clients := make([]uint16, len(h.Clients))
	for i, c := range h.Clients {
		clients[i] = a.internClient(c)
	}
	for _, n := range keep {
		n.geo, n.client = geos[n.geo], clients[n.client]
		a.addNode(n)
	}
	return nil
}

// loadNodesFile restores the node table from NodesFile, if there is one.
func (a *Aggregator) loadNodesFile() {
	if a.cfg.NodesFile == "" {
		return
	}
	f, err := os.Open(a.cfg.NodesFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		slog.Warn("node snapshot not loaded", "err", err)
		return
	}
	defer f.Close()
	if err := a.LoadNodes(f, time.Now()); err != nil {
		slog.Warn("node snapshot not loaded", "err", err)
		return
	}
	slog.Info("node snapshot loaded", "nodes", len(a.nodes))
}

// saveNodesFile writes the node table to NodesFile, replacing it atomically.
func (a *Aggregator) saveNodesFile() {
	if a.cfg.NodesFile == "" {
		return
	}
	tmp := a.cfg.NodesFile + ".tmp"
	err := func() error {
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err := a.SaveNodes(f); err != nil {
			f.Close()
			return err
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(tmp, a.cfg.NodesFile)
	}()
	if err != nil {
		os.Remove(tmp)
		slog.Warn("node snapshot not saved", "err", err)
		return
	}
	slog.Info("node snapshot saved", "nodes", len(a.nodes))
}
