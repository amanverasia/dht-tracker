package agg

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

var (
	lifetimeOrder = []string{"<5m", "5-30m", "30m-2h", "2-6h", "6-24h", ">24h"}
	latencyOrder  = []string{"<50ms", "50-100ms", "100-200ms", "200-500ms", "500ms-1s", ">1s"}
	sizeOrder     = []string{"<10MB", "10-100MB", "100MB-1GB", "1-4GB", "4-16GB", ">16GB"}
	fileOrder     = []string{"1", "2-10", "11-100", "101-1000", ">1000"}
	swarmOrder    = []string{"0", "1-10", "11-100", "101-1000", ">1000"}
	hostingOrder  = []string{"hosting", "residential", "unknown"}
)

func lifetimeIndex(secs int64) int {
	switch {
	case secs < 300:
		return 0
	case secs < 1800:
		return 1
	case secs < 7200:
		return 2
	case secs < 21600:
		return 3
	case secs < 86400:
		return 4
	}
	return 5
}

func latencyBucket(ms float64) string {
	switch {
	case ms < 50:
		return latencyOrder[0]
	case ms < 100:
		return latencyOrder[1]
	case ms < 200:
		return latencyOrder[2]
	case ms < 500:
		return latencyOrder[3]
	case ms < 1000:
		return latencyOrder[4]
	}
	return latencyOrder[5]
}

type counter map[string]*wire.Bucket

func (c counter) add(key, label string, lat, lon float64, n int64) {
	b := c[key]
	if b == nil {
		b = &wire.Bucket{Key: key, Label: label, Lat: lat, Lon: lon}
		c[key] = b
	}
	b.Count += n
}

// top returns the n largest buckets plus an "other" bucket for the rest.
func (c counter) top(n int) []wire.Bucket {
	all := make([]wire.Bucket, 0, len(c))
	for _, b := range c {
		all = append(all, *b)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Count != all[j].Count {
			return all[i].Count > all[j].Count
		}
		return all[i].Key < all[j].Key
	})
	if len(all) <= n {
		return all
	}
	rest := wire.Bucket{Key: "other"}
	for _, b := range all[n:] {
		rest.Count += b.Count
	}
	return append(all[:n], rest)
}

// ordered returns one bucket per key in order, including zero counts.
func ordered(m map[string]int64, order []string) []wire.Bucket {
	out := make([]wire.Bucket, len(order))
	for i, k := range order {
		out[i] = wire.Bucket{Key: k, Count: m[k]}
	}
	return out
}

func fromHist(m map[string]int64) counter {
	c := counter{}
	for k, n := range m {
		c[k] = &wire.Bucket{Key: k, Count: n}
	}
	return c
}

// Snapshot writes the current distributions, synchronously. Network figures
// cover alive nodes.
func (a *Aggregator) Snapshot(ctx context.Context, now time.Time) {
	a.storeSnap(ctx, a.networkSnapshot(now), now)
}

// snapshotAsync builds the network part on the event loop and does the store
// reads and the write on another goroutine. A run still in flight is skipped.
func (a *Aggregator) snapshotAsync(ctx context.Context, now time.Time) {
	snap := a.networkSnapshot(now)
	if a.st == nil || !a.snapBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.snapBusy.Store(false)
		a.storeSnap(ctx, snap, now)
	}()
}

// networkSnapshot reads only aggregator state and must run on its goroutine.
// It counts alive nodes per geo and client index in flat slices over the node
// table, then builds snapshots plus ASN, Country, Ecosystem and Referral feeds.
func (a *Aggregator) networkSnapshot(now time.Time) wire.Snapshot {
	snap := wire.Snapshot{At: now.Unix()}
	cutoff := now.Add(-a.cfg.AliveWindow).Unix()
	t := now.Unix()

	geoCount := len(a.geoTab)
	clientCount := len(a.clientTab)
	geoCountry := make([]int16, geoCount)
	geoHostClass := make([]uint8, geoCount)
	countryIdx := make(map[string]int16, 256)
	var countryISOs, countryLabels []string
	for gi := range a.geoTab {
		g := a.geoTab[gi]
		iso := g.CountryISO
		if iso == "" {
			iso = "??"
		}
		ci, ok := countryIdx[iso]
		if !ok {
			ci = int16(len(countryISOs))
			countryIdx[iso] = ci
			countryISOs = append(countryISOs, iso)
			countryLabels = append(countryLabels, g.Country)
		} else if countryLabels[ci] == "" && g.Country != "" {
			countryLabels[ci] = g.Country
		}
		geoCountry[gi] = ci
		switch {
		case g.ASN == 0:
			geoHostClass[gi] = 2
		case a.geoHosting[gi]:
			geoHostClass[gi] = 0
		default:
			geoHostClass[gi] = 1
		}
	}

	numCountries := len(countryISOs)
	perGeo := make([]int64, geoCount)
	perClient := make([]int64, clientCount)
	cliB51 := make([]int64, clientCount)
	cliB42 := make([]int64, clientCount)
	cliHost := make([]int64, clientCount)
	cliLife := make([][6]int64, clientCount)
	coCount := make([]int64, numCountries)
	coHost := make([]int64, numCountries)
	coRes := make([]int64, numCountries)
	coB51 := make([]int64, numCountries)
	coB42 := make([]int64, numCountries)
	var life [6]int64
	var hostLife [3][6]int64
	var aliveTotal, b51Total, b42Total int64

	for i := range a.nodes {
		n := &a.nodes[i]
		if n.last < cutoff {
			continue
		}
		aliveTotal++
		perGeo[n.geo]++
		perClient[n.client]++
		li := lifetimeIndex(t - n.first)
		life[li]++
		hc := geoHostClass[n.geo]
		hostLife[hc][li]++
		cliLife[n.client][li]++
		if hc == 0 {
			cliHost[n.client]++
		}
		cs := geoCountry[n.geo]
		coCount[cs]++
		switch hc {
		case 0:
			coHost[cs]++
		case 1:
			coRes[cs]++
		}
		if n.hasBEP51() {
			b51Total++
			cliB51[n.client]++
			coB51[cs]++
		}
		if n.hasBEP42() {
			b42Total++
			cliB42[n.client]++
			coB42[cs]++
		}
	}

	countries, cities, asns, clients := counter{}, counter{}, counter{}, counter{}
	hosting := map[string]int64{}
	latSum := make([]float64, numCountries)
	lonSum := make([]float64, numCountries)
	latWt := make([]int64, numCountries)
	for gi, c := range perGeo {
		if c == 0 {
			continue
		}
		g := a.geoTab[gi]
		iso := g.CountryISO
		if iso == "" {
			iso = "??"
		}
		cs := geoCountry[gi]
		if g.Lat != 0 || g.Lon != 0 {
			latSum[cs] += g.Lat * float64(c)
			lonSum[cs] += g.Lon * float64(c)
			latWt[cs] += c
		}
		countries.add(iso, g.Country, 0, 0, c)
		if g.City != "" {
			cities.add(g.City+"|"+iso, g.City, g.Lat, g.Lon, c)
		}
		hosting[hostClassNames[geoHostClass[gi]]] += c
		if g.ASN != 0 {
			asns.add(fmt.Sprintf("AS%d", g.ASN), g.ASOrg, 0, 0, c)
		}
	}
	for ci, c := range perClient {
		if c != 0 {
			clients.add(a.clientTab[ci], "", 0, 0, c)
		}
	}
	lifeM := make(map[string]int64, len(life))
	for i, c := range life {
		lifeM[lifetimeOrder[i]] = c
	}
	lat := map[string]int64{}
	for _, ms := range a.lat5m {
		lat[latencyBucket(ms)]++
	}
	a.lat5m, a.lat5N = nil, 0

	a.publishDerived(now, cutoff, aliveTotal, b51Total, b42Total,
		perGeo, perClient, cliB51, cliB42, cliHost, cliLife,
		geoCountry, countryIdx, countryISOs, countryLabels, coCount, coHost, coRes, coB51, coB42,
		hostLife, latSum, lonSum, latWt)

	snap.Countries, snap.Cities, snap.ASNs, snap.Clients = countries.top(60), cities.top(200), asns.top(50), clients.top(30)
	snap.Hosting, snap.Lifetime, snap.Latency = ordered(hosting, hostingOrder), ordered(lifeM, lifetimeOrder), ordered(lat, latencyOrder)
	return snap
}

var hostClassNames = [3]string{"hosting", "residential", "unknown"}

// storeSnapshot adds the torrent figures, script breakdown, daily rollup, and
// writes the snapshot. It touches only the store, so it may run on any goroutine.
func (a *Aggregator) storeSnapshot(ctx context.Context, snap wire.Snapshot, now time.Time) {
	if a.st != nil {
		if h, err := a.st.Hists(ctx); err == nil {
			snap.Categories, snap.Extensions = fromHist(h.Categories).top(20), fromHist(h.Extensions).top(50)
			snap.Sizes, snap.FileCounts, snap.Swarms = ordered(h.Sizes, sizeOrder), ordered(h.FileCounts, fileOrder), ordered(h.Swarms, swarmOrder)
		} else if ctx.Err() == nil {
			slog.Warn("snapshot hists failed", "err", err)
		}
		if rows, err := a.st.Names(ctx, now.Add(-48*time.Hour)); err == nil {
			snap.Words = Trending(rows, now, 6*time.Hour, 50)
			snap.Scripts = ScriptCounts(rows)
		}
		b, _ := json.Marshal(snap)
		if err := a.st.WriteSnapshot(ctx, now, b); err != nil && ctx.Err() == nil {
			slog.Warn("write snapshot failed", "err", err)
		}
		a.updateDailyRollup(ctx, snap, now)
	}
}

func topNonOther(bs []wire.Bucket, n int) []wire.Bucket {
	out := make([]wire.Bucket, 0, min(n, len(bs)))
	for _, b := range bs {
		if b.Key == "other" || b.Key == "??" {
			continue
		}
		out = append(out, b)
		if len(out) == n {
			break
		}
	}
	return out
}

func (a *Aggregator) updateDailyRollup(ctx context.Context, snap wire.Snapshot, now time.Time) {
	day := now.UTC().Format("2006-01-02")
	dayStart := now.UTC().Truncate(24 * time.Hour)
	r := wire.DailyRollup{
		Day:           day,
		TopCountries:  topNonOther(snap.Countries, 10),
		TopClients:    topNonOther(snap.Clients, 10),
		TopCategories: topNonOther(snap.Categories, 10),
	}
	if w, err := a.st.Window(ctx); err == nil {
		r.TorrentsIndexed, r.BytesIndexed = int64(w.Count), w.Bytes
	}
	if lm, err := a.st.LatestMetrics(ctx, []string{"nodes_alive", "nodes_seen_48h", "queries_sent", "response_rate", "bep51_pct", "bep42_pct"}, dayStart); err == nil {
		if m := lm["nodes_alive"]; m.N > 0 {
			r.NodesAliveAvg = int64(m.Sum / float64(m.N))
		}
		if m := lm["nodes_seen_48h"]; m.N > 0 {
			r.NodesSeenAvg = int64(m.Sum / float64(m.N))
		}
		if m := lm["queries_sent"]; m.N > 0 {
			r.QueriesPerSec = (m.Sum / float64(m.N)) / 60.0
		}
		if m := lm["response_rate"]; m.N > 0 {
			r.ResponseRate = m.Sum / float64(m.N)
		}
		if m := lm["bep51_pct"]; m.N > 0 {
			r.BEP51Pct = m.Sum / float64(m.N)
		}
		if m := lm["bep42_pct"]; m.N > 0 {
			r.BEP42Pct = m.Sum / float64(m.N)
		}
	}
	if pts, err := a.st.Series(ctx, "nodes_alive", dayStart); err == nil {
		var peak float64
		for _, p := range pts {
			peak = max(peak, p.Value)
		}
		r.NodesAlivePeak = int64(peak)
	}
	b, _ := json.Marshal(r)
	if err := a.st.UpsertDailyRollup(ctx, day, b); err != nil && ctx.Err() == nil {
		slog.Warn("upsert daily rollup failed", "err", err)
	}
}

const (
	// asDetailN is how many networks the explorer describes.
	asDetailN = 50
	// countryDetailN is how many countries the explorer describes.
	countryDetailN = 80
	// ecoClientN is how many clients appear in the matrix.
	ecoClientN = 20
	// asFloor leaves out rows with fewer alive nodes than this, so a small row
	// can never single out one machine.
	asFloor = 5
	// asRows is how many breakdown rows each entity lists.
	asRows = 8
)

func floorBuckets(bs []wire.Bucket) []wire.Bucket {
	kept := make([]wire.Bucket, 0, len(bs))
	for _, b := range bs {
		if b.Key != "other" && b.Count >= asFloor {
			kept = append(kept, b)
		}
	}
	return kept
}

func pct(part, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return 100 * float64(part) / float64(total)
}

// publishDerived builds /api/asns, /api/countries, /api/ecosystem and
// /api/referrals using one shared second pass over alive nodes.
func (a *Aggregator) publishDerived(
	now time.Time, cutoff, aliveTotal, b51Total, b42Total int64,
	perGeo, perClient, cliB51, cliB42, cliHost []int64, cliLife [][6]int64,
	geoCountry []int16, countryIdx map[string]int16, countryISOs, countryLabels []string,
	coCount, coHost, coRes, coB51, coB42 []int64,
	hostLife [3][6]int64, latSum, lonSum []float64, latWt []int64,
) {
	// 1. Top ASNs from perGeo.
	type netAgg struct {
		asn       uint32
		org       string
		total     int64
		countries counter
	}
	nets := map[uint32]*netAgg{}
	var knownASNodes int64
	for gi, c := range perGeo {
		g := a.geoTab[gi]
		if c == 0 || g.ASN == 0 {
			continue
		}
		knownASNodes += c
		n := nets[g.ASN]
		if n == nil {
			n = &netAgg{asn: g.ASN, countries: counter{}}
			nets[g.ASN] = n
		}
		n.total += c
		if n.org == "" {
			n.org = g.ASOrg
		}
		iso := g.CountryISO
		if iso == "" {
			iso = "??"
		}
		n.countries.add(iso, g.Country, 0, 0, c)
	}
	asRanked := make([]*netAgg, 0, len(nets))
	for _, n := range nets {
		asRanked = append(asRanked, n)
	}
	sort.Slice(asRanked, func(i, j int) bool {
		if asRanked[i].total != asRanked[j].total {
			return asRanked[i].total > asRanked[j].total
		}
		return asRanked[i].asn < asRanked[j].asn
	})
	if len(asRanked) > asDetailN {
		asRanked = asRanked[:asDetailN]
	}
	asIdx := make(map[uint32]int, len(asRanked))
	for i, n := range asRanked {
		asIdx[n.asn] = i
	}
	geoNet := make([]int16, len(a.geoTab))
	for gi := range geoNet {
		geoNet[gi] = -1
		if asn := a.geoTab[gi].ASN; asn != 0 {
			if i, ok := asIdx[asn]; ok {
				geoNet[gi] = int16(i)
			}
		}
	}

	// 2. Countries >= asFloor, ordered by alive nodes descending.
	type coRank struct {
		idx   int
		iso   string
		label string
		count int64
	}
	var coRanked []coRank
	for ci, iso := range countryISOs {
		if iso == "??" || coCount[ci] < asFloor {
			continue
		}
		coRanked = append(coRanked, coRank{idx: ci, iso: iso, label: countryLabels[ci], count: coCount[ci]})
	}
	sort.Slice(coRanked, func(i, j int) bool {
		if coRanked[i].count != coRanked[j].count {
			return coRanked[i].count > coRanked[j].count
		}
		return coRanked[i].iso < coRanked[j].iso
	})
	if len(coRanked) > countryDetailN {
		coRanked = coRanked[:countryDetailN]
	}
	coSlot := make([]int16, len(countryISOs))
	for i := range coSlot {
		coSlot[i] = -1
	}
	coASNs := make([]counter, len(coRanked))
	coCities := make([]counter, len(coRanked))
	for i, cr := range coRanked {
		coSlot[cr.idx] = int16(i)
		coASNs[i] = counter{}
		coCities[i] = counter{}
	}
	for gi, c := range perGeo {
		if c == 0 {
			continue
		}
		cs := coSlot[geoCountry[gi]]
		if cs < 0 {
			continue
		}
		g := a.geoTab[gi]
		if g.ASN != 0 {
			coASNs[cs].add(fmt.Sprintf("AS%d", g.ASN), g.ASOrg, 0, 0, c)
		}
		if g.City != "" {
			coCities[cs].add(g.City+"|"+g.CountryISO, g.City, g.Lat, g.Lon, c)
		}
	}

	// 3. Ecosystem clients >= asFloor.
	type cliRank struct {
		ci    int
		key   string
		count int64
	}
	var allClients []cliRank
	for ci, c := range perClient {
		if c >= asFloor {
			allClients = append(allClients, cliRank{ci: ci, key: a.clientTab[ci], count: c})
		}
	}
	sort.Slice(allClients, func(i, j int) bool {
		if allClients[i].count != allClients[j].count {
			return allClients[i].count > allClients[j].count
		}
		return allClients[i].key < allClients[j].key
	})
	ecoN := min(len(allClients), ecoClientN)
	ecoRanked := allClients[:ecoN]
	ecoSlot := make([]int16, len(a.clientTab))
	for i := range ecoSlot {
		ecoSlot[i] = -1
	}
	for i, cr := range ecoRanked {
		ecoSlot[cr.ci] = int16(i)
	}

	// 4. Shared second pass over alive nodes for AS clients, Country clients, and Client countries.
	asClients := make([][]int64, len(asRanked))
	for i := range asClients {
		asClients[i] = make([]int64, len(a.clientTab))
	}
	coClients := make([][]int64, len(coRanked))
	for i := range coClients {
		coClients[i] = make([]int64, len(a.clientTab))
	}
	ecoCountries := make([][]int64, len(ecoRanked))
	for i := range ecoCountries {
		ecoCountries[i] = make([]int64, len(coRanked))
	}
	if len(asRanked) > 0 || len(coRanked) > 0 {
		for i := range a.nodes {
			n := &a.nodes[i]
			if n.last < cutoff {
				continue
			}
			if ni := geoNet[n.geo]; ni >= 0 {
				asClients[ni][n.client]++
			}
			if cs := coSlot[geoCountry[n.geo]]; cs >= 0 {
				coClients[cs][n.client]++
				if es := ecoSlot[n.client]; es >= 0 {
					ecoCountries[es][cs]++
				}
			}
		}
	}

	// Publish /api/asns.
	asOut := wire.ASNs{At: now.Unix(), Total: knownASNodes, ASNs: make([]wire.ASInfo, 0, len(asRanked))}
	for i, n := range asRanked {
		clients := counter{}
		for ci, c := range asClients[i] {
			if c != 0 {
				clients.add(a.clientTab[ci], "", 0, 0, c)
			}
		}
		asOut.ASNs = append(asOut.ASNs, wire.ASInfo{
			Key: fmt.Sprintf("AS%d", n.asn), Org: n.org, Count: n.total, Hosting: geo.IsHosting(n.org),
			Countries: floorBuckets(n.countries.top(asRows)), Clients: floorBuckets(clients.top(asRows)),
		})
	}
	if b, err := json.Marshal(asOut); err == nil {
		a.asns.Store(&b)
	}

	// Publish /api/countries and prepare /api/ecosystem compliance.
	coOut := wire.Countries{At: now.Unix(), Total: aliveTotal, Countries: make([]wire.CountryInfo, 0, len(coRanked))}
	compliance := make([]wire.CountryCompliance, 0, len(coRanked))
	for i, cr := range coRanked {
		clients := counter{}
		for ci, c := range coClients[i] {
			if c != 0 {
				clients.add(a.clientTab[ci], "", 0, 0, c)
			}
		}
		b51p := pct(coB51[cr.idx], cr.count)
		b42p := pct(coB42[cr.idx], cr.count)
		coOut.Countries = append(coOut.Countries, wire.CountryInfo{
			Key: cr.iso, Label: cr.label, Count: cr.count,
			Hosting: coHost[cr.idx], Residential: coRes[cr.idx],
			BEP51Pct: b51p, BEP42Pct: b42p,
			ASNs:    floorBuckets(coASNs[i].top(asRows)),
			Clients: floorBuckets(clients.top(asRows)),
			Cities:  floorBuckets(coCities[i].top(asRows)),
		})
		var avgRTT float64
		if rs, ok := a.latCountry[cr.iso]; ok && rs.n > 0 {
			avgRTT = rs.sum / float64(rs.n)
		}
		compliance = append(compliance, wire.CountryCompliance{
			Key: cr.iso, Label: cr.label, Count: cr.count,
			BEP42Pct: b42p, BEP51Pct: b51p, AvgRTTMs: avgRTT,
		})
	}
	if b, err := json.Marshal(coOut); err == nil {
		a.countries.Store(&b)
	}

	// Publish /api/ecosystem.
	ecoClientsOut := make([]wire.ClientEco, 0, len(ecoRanked))
	for i, cr := range ecoRanked {
		coBuckets := counter{}
		for cs, cnt := range ecoCountries[i] {
			if cnt != 0 {
				coBuckets.add(coRanked[cs].iso, coRanked[cs].label, 0, 0, cnt)
			}
		}
		lifeSlice := make([]int64, 6)
		copy(lifeSlice, cliLife[cr.ci][:])
		ecoClientsOut = append(ecoClientsOut, wire.ClientEco{
			Key: cr.key, Count: cr.count, SharePct: pct(cr.count, aliveTotal),
			BEP51Pct: pct(cliB51[cr.ci], cr.count), BEP42Pct: pct(cliB42[cr.ci], cr.count),
			HostingPct: pct(cliHost[cr.ci], cr.count), Lifetimes: lifeSlice,
			Countries: floorBuckets(coBuckets.top(asRows)),
		})
	}
	exoticOut := []wire.Bucket{}
	if len(allClients) > 8 {
		for _, cr := range allClients[8:] {
			if strings.EqualFold(cr.key, "unknown") {
				continue
			}
			exoticOut = append(exoticOut, wire.Bucket{Key: cr.key, Count: cr.count})
			if len(exoticOut) == 20 {
				break
			}
		}
	}
	prefOut := []wire.PrefixLatency{}
	for bits := 0; bits < len(a.latPref); bits++ {
		xs := a.latPref[bits]
		if len(xs) == 0 {
			continue
		}
		p := percentiles(xs, 0.5, 0.9)
		prefOut = append(prefOut, wire.PrefixLatency{Bits: bits, Count: a.latPrefN[bits], P50Ms: p[0], P90Ms: p[1]})
		a.latPref[bits], a.latPrefN[bits] = nil, 0
	}
	a.latCountry = map[string]rttSum{}

	ecoOut := wire.Ecosystem{
		At: now.Unix(), Total: aliveTotal, BEP42Pct: pct(b42Total, aliveTotal), BEP51Pct: pct(b51Total, aliveTotal),
		Clients: ecoClientsOut, ExoticClients: exoticOut, Compliance: compliance,
		HostingLifetimes: wire.HostingLifetimes{
			Hosting:     append([]int64(nil), hostLife[0][:]...),
			Residential: append([]int64(nil), hostLife[1][:]...),
			Unknown:     append([]int64(nil), hostLife[2][:]...),
		},
		PrefixLatency: prefOut,
	}
	if b, err := json.Marshal(ecoOut); err == nil {
		a.ecosystem.Store(&b)
	}

	// Publish /api/referrals (apply >= asFloor on flows).
	flows := []wire.CountryFlow{}
	activeCountries := map[string]bool{}
	for pair, cnt := range a.refCountry {
		if cnt < asFloor {
			continue
		}
		flows = append(flows, wire.CountryFlow{From: pair[0], To: pair[1], Count: cnt})
	}
	sort.Slice(flows, func(i, j int) bool {
		if flows[i].Count != flows[j].Count {
			return flows[i].Count > flows[j].Count
		}
		if flows[i].From != flows[j].From {
			return flows[i].From < flows[j].From
		}
		return flows[i].To < flows[j].To
	})
	if len(flows) > 80 {
		flows = flows[:80]
	}
	for _, f := range flows {
		activeCountries[f.From] = true
		activeCountries[f.To] = true
	}
	nodes := []wire.CountryCoord{}
	for iso := range activeCountries {
		ci, ok := countryIdx[iso]
		if !ok || latWt[ci] == 0 {
			continue
		}
		nodes = append(nodes, wire.CountryCoord{
			Key: iso, Label: countryLabels[ci],
			Lat: latSum[ci] / float64(latWt[ci]), Lon: lonSum[ci] / float64(latWt[ci]),
			Count: coCount[ci],
		})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Count != nodes[j].Count {
			return nodes[i].Count > nodes[j].Count
		}
		return nodes[i].Key < nodes[j].Key
	})
	hFlows := []wire.HostingFlow{}
	for pair, cnt := range a.refHosting {
		if cnt < asFloor {
			continue
		}
		hFlows = append(hFlows, wire.HostingFlow{From: pair[0], To: pair[1], Count: cnt})
	}
	sort.Slice(hFlows, func(i, j int) bool {
		if hFlows[i].Count != hFlows[j].Count {
			return hFlows[i].Count > hFlows[j].Count
		}
		if hFlows[i].From != hFlows[j].From {
			return hFlows[i].From < hFlows[j].From
		}
		return hFlows[i].To < hFlows[j].To
	})
	winS := 0
	if a.refSince > 0 && now.Unix() > a.refSince {
		winS = int(now.Unix() - a.refSince)
	}
	refOut := wire.Referrals{At: now.Unix(), WindowS: winS, Total: a.refTotal, Nodes: nodes, Flows: flows, Hosting: hFlows}
	if b, err := json.Marshal(refOut); err == nil {
		a.referrals.Store(&b)
	}
	a.refCountry = map[[2]string]int64{}
	a.refHosting = map[[2]string]int64{}
	a.refTotal, a.refSince = 0, 0
}
