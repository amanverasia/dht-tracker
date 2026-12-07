package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// This file holds the read-only aggregate endpoints behind the Stats tabs and
// overlays. Each answers from a cache (ttlCache or the aggregator's own), so a
// burst of visitors costs one query, and each returns counts, labels and ring
// slices only.

const (
	// insightsTTL is how long the torrent aggregates (full-table group-bys)
	// are reused.
	insightsTTL = 5 * time.Minute
	// boardsTTL is how long a leaderboard is reused.
	boardsTTL = time.Minute
	// historyEvery spaces the sampled snapshots behind /api/history.
	historyEvery = 30 * time.Minute
)

// serveCached answers with a cached JSON body, or a 500.
func (s *Server) serveCached(w http.ResponseWriter, r *http.Request, c *ttlCache, key, cacheControl string, build func(context.Context) (any, error)) {
	body, err := c.get(r.Context(), key, build)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cacheControl)
	w.Write(body)
}

// handleSnapshots lists the stored snapshot times, so the timelapse can ask
// for each by its exact time (no redirect).
func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, s.short, "snapshots", "public, max-age=60", func(ctx context.Context) (any, error) {
		times, err := s.st.SnapshotTimes(ctx)
		if times == nil {
			times = []int64{}
		}
		return wire.SnapshotTimes{Times: times}, err
	})
}

// topN returns the first n buckets other than the "other" roll-up, plus a
// recomputed "other" holding everything else.
func topN(bs []wire.Bucket, n int) []wire.Bucket {
	var total int64
	out := make([]wire.Bucket, 0, n+1)
	for _, b := range bs {
		total += b.Count
		if b.Key != "other" && len(out) < n {
			out = append(out, wire.Bucket{Key: b.Key, Label: b.Label, Count: b.Count})
		}
	}
	for _, b := range out {
		total -= b.Count
	}
	if total > 0 {
		out = append(out, wire.Bucket{Key: "other", Count: total})
	}
	return out
}

// handleHistory serves the snapshot series behind client share over time and
// the day/night heatmap: about one snapshot per half hour, trimmed to the top
// clients and countries.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, s.agg, "history", "public, max-age=120", func(ctx context.Context) (any, error) {
		rows, err := s.st.SampledSnapshots(ctx, time.Now().Add(-48*time.Hour), historyEvery)
		if err != nil {
			return nil, err
		}
		out := wire.History{Points: make([]wire.HistoryPoint, 0, len(rows))}
		for _, row := range rows {
			var snap struct {
				Countries []wire.Bucket `json:"countries"`
				Clients   []wire.Bucket `json:"clients"`
			}
			if json.Unmarshal(row.Data, &snap) != nil {
				continue
			}
			out.Points = append(out.Points, wire.HistoryPoint{At: row.At, Countries: topN(snap.Countries, 15), Clients: topN(snap.Clients, 10)})
		}
		return out, nil
	})
}

// handleASNs serves the network-owner explorer's data, cached by the
// aggregator (it is the only holder of the per-network client mix).
func (s *Server) handleASNs(w http.ResponseWriter, r *http.Request) {
	ks, ok := s.live.(interface{ ASNsJSON() []byte })
	if !ok {
		writeJSON(w, "public, max-age=60", wire.ASNs{ASNs: []wire.ASInfo{}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(ks.ASNsJSON())
}

func (s *Server) handleCountries(w http.ResponseWriter, r *http.Request) {
	src, ok := s.live.(interface{ CountriesJSON() []byte })
	if !ok {
		writeJSON(w, "public, max-age=60", wire.Countries{Countries: []wire.CountryInfo{}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(src.CountriesJSON())
}

func (s *Server) handleEcosystem(w http.ResponseWriter, r *http.Request) {
	src, ok := s.live.(interface{ EcosystemJSON() []byte })
	if !ok {
		writeJSON(w, "public, max-age=60", wire.Ecosystem{
			Clients: []wire.ClientEco{}, ExoticClients: []wire.Bucket{}, Compliance: []wire.CountryCompliance{},
			HostingLifetimes: wire.HostingLifetimes{Hosting: []int64{}, Residential: []int64{}, Unknown: []int64{}},
			PrefixLatency:    []wire.PrefixLatency{},
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(src.EcosystemJSON())
}

func (s *Server) handleReferrals(w http.ResponseWriter, r *http.Request) {
	src, ok := s.live.(interface{ ReferralsJSON() []byte })
	if !ok {
		writeJSON(w, "public, max-age=60", wire.Referrals{Nodes: []wire.CountryCoord{}, Flows: []wire.CountryFlow{}, Hosting: []wire.HostingFlow{}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(src.ReferralsJSON())
}

var archiveDays = map[string]int{"30": 30, "90": 90, "365": 365}

func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("days")
	if raw == "" {
		raw = "30"
	}
	days, ok := archiveDays[raw]
	if !ok {
		bad(w, "days must be 30, 90 or 365")
		return
	}
	s.serveCached(w, r, s.agg, "archive:"+strconv.Itoa(days), "public, max-age=300", func(ctx context.Context) (any, error) {
		rows, err := s.st.DailyRollups(ctx, days)
		if err != nil {
			return nil, err
		}
		out := wire.Archive{Days: days, Rollups: make([]wire.DailyRollup, 0, len(rows))}
		for _, row := range rows {
			var roll wire.DailyRollup
			if json.Unmarshal(row.Data, &roll) == nil {
				out.Rollups = append(out.Rollups, roll)
			}
		}
		return out, nil
	})
}

// handleKeyspace serves alive-node counts for each of the ring's 360 slices.
func (s *Server) handleKeyspace(w http.ResponseWriter, r *http.Request) {
	ks, ok := s.live.(interface{ KeyspaceJSON() []byte })
	if !ok {
		writeJSON(w, "public, max-age=10", wire.Keyspace{Nodes: make([]int, 360), HotSlices: []int{}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=10")
	w.Write(ks.KeyspaceJSON())
}

// handleLookups serves the latest finished lookups, anonymised to ring slices.
func (s *Server) handleLookups(w http.ResponseWriter, r *http.Request) {
	out := wire.Lookups{Lookups: []wire.LookupTrace{}}
	if s.cfg.Lookups != nil {
		out.Lookups = append(out.Lookups, s.cfg.Lookups(5)...)
	}
	writeJSON(w, "public, max-age=5", out)
}

var extPattern = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

// treemapExts is how many file types each category tile lists before "other".
const treemapExts = 8

func (s *Server) buildInsights(ctx context.Context) (any, error) {
	now := time.Now()
	since := now.Add(-48 * time.Hour).Truncate(time.Hour)
	hourRows, err := s.st.CategoryHours(ctx, since)
	if err != nil {
		return nil, err
	}
	byHour := map[int64]map[string]int64{}
	for _, r := range hourRows {
		if byHour[r.Hour] == nil {
			byHour[r.Hour] = map[string]int64{}
		}
		byHour[r.Hour][r.Category] += r.Count
	}
	out := wire.Insights{At: now.Unix(), LifetimeBuckets: store.LifetimeBuckets}
	for t := since.Unix(); t <= now.Unix(); t += 3600 {
		c := byHour[t]
		if c == nil {
			c = map[string]int64{}
		}
		out.Hours = append(out.Hours, wire.CategoryHour{T: t, Counts: c})
	}

	life, err := s.st.LifetimeCounts(ctx)
	if err != nil {
		return nil, err
	}
	cats := make([]string, 0, len(life))
	for c := range life {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	out.Lifetimes = []wire.Lifetime{}
	for _, c := range cats {
		var total int64
		for _, n := range life[c] {
			total += n
		}
		out.Lifetimes = append(out.Lifetimes, wire.Lifetime{Category: c, Counts: life[c], Total: total})
	}

	catRows, err := s.st.CategoryBytes(ctx)
	if err != nil {
		return nil, err
	}
	extRows, err := s.st.ExtBytes(ctx)
	if err != nil {
		return nil, err
	}
	exts := map[string][]store.ExtBytesRow{}
	for _, e := range extRows {
		exts[e.Category] = append(exts[e.Category], e)
	}
	out.Treemap = []wire.TreemapTile{}
	for _, c := range catRows {
		tile := wire.TreemapTile{Category: c.Category, Bytes: c.Bytes, Count: c.Count}
		if c.Category != wire.AdultCategory {
			tile.Exts = treemapTop(exts[c.Category])
		}
		out.Treemap = append(out.Treemap, tile)
	}
	sort.Slice(out.Treemap, func(i, j int) bool { return out.Treemap[i].Bytes > out.Treemap[j].Bytes })

	if sh, err := s.st.SwarmHealth(ctx); err != nil {
		return nil, err
	} else {
		out.SwarmHealth = make([]wire.SwarmHealth, 0, len(sh))
		for _, r := range sh {
			out.SwarmHealth = append(out.SwarmHealth, wire.SwarmHealth{
				Category: r.Category, Unscraped: r.Unscraped, Dead: r.Dead,
				LeechHeavy: r.LeechHeavy, Balanced: r.Balanced, Healthy: r.Healthy,
			})
		}
	}
	if pts, err := s.st.SwarmSampleRows(ctx, 400); err != nil {
		return nil, err
	} else {
		out.SwarmPoints = make([]wire.SwarmPoint, 0, min(len(pts), 300))
		for _, t := range pts {
			wt := wire.FromTorrent(t, false)
			if wt.Masked {
				continue
			}
			out.SwarmPoints = append(out.SwarmPoints, wire.SwarmPoint{
				Category: wt.Category, Size: wt.Size, Seeders: wt.Seeders, Leechers: wt.Leechers,
			})
			if len(out.SwarmPoints) == 300 {
				break
			}
		}
	}
	if srcs, err := s.st.SourceStats(ctx, since); err != nil {
		return nil, err
	} else {
		out.Sources = make([]wire.SourceStat, 0, len(srcs))
		for _, sr := range srcs {
			catsList := make([]wire.Bucket, 0, len(sr.Categories))
			for k, n := range sr.Categories {
				catsList = append(catsList, wire.Bucket{Key: k, Count: n})
			}
			sort.Slice(catsList, func(i, j int) bool {
				if catsList[i].Count != catsList[j].Count {
					return catsList[i].Count > catsList[j].Count
				}
				return catsList[i].Key < catsList[j].Key
			})
			out.Sources = append(out.Sources, wire.SourceStat{
				Source: sr.Source, Count: sr.Count, Bytes: sr.Bytes,
				AvgSize: sr.AvgSize, AvgSeeders: sr.AvgSeeders, AvgLeechers: sr.AvgLeechers,
				Categories: catsList,
			})
		}
	}
	return out, nil
}

// treemapTop keeps a category's biggest file types and folds the rest (and
// any odd-looking extension) into "other".
func treemapTop(rows []store.ExtBytesRow) []wire.ExtBytes {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		return rows[i].Ext < rows[j].Ext
	})
	var out []wire.ExtBytes
	var rest wire.ExtBytes
	for _, r := range rows {
		if len(out) < treemapExts && extPattern.MatchString(r.Ext) {
			out = append(out, wire.ExtBytes{Ext: r.Ext, Bytes: r.Bytes, Count: r.Count})
			continue
		}
		rest.Bytes += r.Bytes
		rest.Count += r.Count
	}
	if rest.Count > 0 {
		rest.Ext = "other"
		out = append(out, rest)
	}
	return out
}

// handleInsights serves the torrent aggregates: new torrents per category
// per hour, how long torrents stay active, and bytes by category and type.
func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, s.agg, "insights", "public, max-age=120", s.buildInsights)
}

var boardWindows = map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "48h": 48 * time.Hour}

const boardSize = 10

// boardRows turns stored torrents into rows, dropping any that are masked:
// leaderboards leave adult and denylisted torrents out rather than show them.
func boardRows(ts []store.Torrent) []wire.Torrent {
	out := []wire.Torrent{}
	for _, t := range ts {
		wt := wire.FromTorrent(t, false)
		if wt.Masked {
			continue
		}
		if out = append(out, wt); len(out) == boardSize {
			break
		}
	}
	return out
}

func (s *Server) buildBoards(window string) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		since := time.Now().Add(-boardWindows[window])
		// Over-fetch: denylisted rows are dropped after the query.
		swarms, err := s.st.BiggestSwarms(ctx, since, boardSize*4)
		if err != nil {
			return nil, err
		}
		large, err := s.st.LargestNew(ctx, since, boardSize*4)
		if err != nil {
			return nil, err
		}
		cs, err := s.st.Complaints(ctx, since, boardSize)
		if err != nil {
			return nil, err
		}
		out := wire.Leaderboards{Window: window, Swarms: boardRows(swarms), Large: boardRows(large), Complaints: []wire.Complaint{}}
		for _, c := range cs {
			out.Complaints = append(out.Complaints, wire.Complaint{Category: c.Category, Count: c.Count, Reasons: c.Reasons})
		}
		return out, nil
	}
}

// handleLeaderboards serves the three boards for a window (1h, 24h or 48h).
func (s *Server) handleLeaderboards(w http.ResponseWriter, r *http.Request) {
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "24h"
	}
	if _, ok := boardWindows[window]; !ok {
		bad(w, "window must be 1h, 24h or 48h")
		return
	}
	s.serveCached(w, r, s.short, "boards:"+window, "public, max-age=60", s.buildBoards(window))
}

var wireAllowedMethods = map[string]bool{
	"": true, "ping": true, "find_node": true, "get_peers": true,
	"announce_peer": true, "sample_infohashes": true, "other": true,
}

func (s *Server) handleAPIWire(w http.ResponseWriter, r *http.Request) {
	m := r.URL.Query().Get("method")
	if !wireAllowedMethods[m] {
		bad(w, "unknown method filter")
		return
	}
	limit, ok := intParam(r, "limit", 50, 120)
	if !ok {
		bad(w, "limit must be 1-120")
		return
	}
	frames := []wire.WireFrame{}
	if src, ok := s.live.(interface {
		WireFrames(method string, limit int) []wire.WireFrame
	}); ok {
		frames = src.WireFrames(m, limit)
	}
	writeJSON(w, "no-store", wire.WireLog{Frames: frames})
}
