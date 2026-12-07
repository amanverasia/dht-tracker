package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

const (
	ttyStreamsPerVisitor = 4
	ttyStreamsMaxTotal   = 64
	ttyStreamMaxDuration = 5 * time.Minute

	liveSparkMax    = 120
	liveFeedMax     = 50
	liveFeedVisible = 10
)

func (s *Server) acquireTTYStream(key string) (func(), bool) {
	s.ttyMu.Lock()
	defer s.ttyMu.Unlock()
	if s.ttyStreams == nil {
		s.ttyStreams = map[string]int{}
	}
	if s.ttyTotal >= ttyStreamsMaxTotal || s.ttyStreams[key] >= ttyStreamsPerVisitor {
		return nil, false
	}
	s.ttyTotal++
	s.ttyStreams[key]++
	return func() {
		s.ttyMu.Lock()
		defer s.ttyMu.Unlock()
		s.ttyTotal = max(0, s.ttyTotal-1)
		if s.ttyStreams[key] <= 1 {
			delete(s.ttyStreams, key)
		} else {
			s.ttyStreams[key]--
		}
	}, true
}

func isOnceReq(r *http.Request) bool {
	v := r.URL.Query().Get("once")
	return v == "1" || strings.EqualFold(v, "true")
}

func initSSEHeaders(w http.ResponseWriter) *http.ResponseController {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	return http.NewResponseController(w)
}

func writeFlush(w http.ResponseWriter, rc *http.ResponseController, msg string) bool {
	_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := w.Write([]byte(msg)); err != nil {
		return false
	}
	_ = rc.Flush()
	return true
}

func appendLivePoints(dst, src []wire.Point, maxLen int) []wire.Point {
	out := make([]wire.Point, 0, len(dst)+len(src))
	out = append(out, dst...)
	out = append(out, src...)
	if len(out) > maxLen {
		out = append([]wire.Point(nil), out[len(out)-maxLen:]...)
	}
	return out
}

func capLivePoints(src []wire.Point, maxLen int) []wire.Point {
	if len(src) > maxLen {
		src = src[len(src)-maxLen:]
	}
	out := make([]wire.Point, len(src))
	copy(out, src)
	return out
}

func dedupeLiveFeed(items []wire.FeedItem, maxLen int) []wire.FeedItem {
	out := make([]wire.FeedItem, 0, min(maxLen, len(items)))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		if _, ok := seen[it.Infohash]; ok {
			continue
		}
		seen[it.Infohash] = struct{}{}
		out = append(out, it)
		if len(out) >= maxLen {
			break
		}
	}
	return out
}

// mergeLiveFrame folds an incoming state or 1 Hz delta frame into the rolling
// stream snapshot so sparklines and the feed accumulate across ticks.
func mergeLiveFrame(base, delta wire.Frame) wire.Frame {
	if delta.Type == "state" {
		out := delta
		out.Spark = wire.Spark{
			Queries:      capLivePoints(delta.Spark.Queries, liveSparkMax),
			Discovered:   capLivePoints(delta.Spark.Discovered, liveSparkMax),
			ResponseRate: capLivePoints(delta.Spark.ResponseRate, liveSparkMax),
		}
		out.Feed = dedupeLiveFeed(delta.Feed, liveFeedMax)
		return out
	}
	out := base
	out.Type = "state"
	out.At = delta.At
	out.KPI = delta.KPI
	if len(delta.Ring.Slices) > 0 {
		out.Ring = delta.Ring
	}
	out.Spark = wire.Spark{
		Queries:      appendLivePoints(base.Spark.Queries, delta.Spark.Queries, liveSparkMax),
		Discovered:   appendLivePoints(base.Spark.Discovered, delta.Spark.Discovered, liveSparkMax),
		ResponseRate: appendLivePoints(base.Spark.ResponseRate, delta.Spark.ResponseRate, liveSparkMax),
	}
	if delta.FeedRevision != base.FeedRevision {
		out.FeedRevision = delta.FeedRevision
		out.Feed = dedupeLiveFeed(delta.Feed, liveFeedMax)
	} else if len(delta.Feed) > 0 {
		merged := make([]wire.FeedItem, 0, len(delta.Feed)+len(base.Feed))
		// Delta feeds arrive oldest-first; prepend reversed so newest is at index 0.
		for i := len(delta.Feed) - 1; i >= 0; i-- {
			merged = append(merged, delta.Feed[i])
		}
		merged = append(merged, base.Feed...)
		out.Feed = dedupeLiveFeed(merged, liveFeedMax)
	}
	return out
}

func visibleFeedCount(feed []wire.FeedItem) int {
	n := 0
	for _, it := range feed {
		if !it.Masked && it.Category != wire.AdultCategory {
			n++
		}
	}
	return n
}

func (s *Server) liveFrameOnly() wire.Frame {
	var frame wire.Frame
	if s.live != nil {
		_ = json.Unmarshal(s.live.LiveLiteJSON(), &frame)
	}
	return frame
}

func (s *Server) cachedKeyspace() wire.Keyspace {
	if s.live == nil {
		return wire.Keyspace{}
	}
	src, ok := s.live.(interface{ KeyspaceJSON() []byte })
	if !ok {
		return wire.Keyspace{}
	}
	raw := src.KeyspaceJSON()
	s.ksMu.Lock()
	defer s.ksMu.Unlock()
	if bytes.Equal(raw, s.ksRaw) {
		return s.ksVal
	}
	var ks wire.Keyspace
	if json.Unmarshal(raw, &ks) == nil {
		s.ksRaw = append([]byte(nil), raw...)
		s.ksVal = ks
	}
	return s.ksVal
}

func mergeRecentIntoFeed(feed []wire.FeedItem, recent []store.Torrent) []wire.FeedItem {
	out := dedupeLiveFeed(feed, liveFeedMax)
	seen := make(map[string]struct{}, len(out))
	for _, it := range out {
		seen[it.Infohash] = struct{}{}
	}
	for _, t := range recent {
		ih := t.Infohash.String()
		if _, ok := seen[ih]; ok || t.Category == wire.AdultCategory {
			continue
		}
		wt := wire.FromTorrent(t, false)
		if wt.Masked {
			continue
		}
		seen[ih] = struct{}{}
		out = append(out, wire.FeedItem{
			Infohash: wt.Infohash,
			Name:     wt.Name,
			Size:     wt.Size,
			Files:    wt.Files,
			Category: wt.Category,
			Seeders:  wt.Seeders,
			Leechers: wt.Leechers,
			Scraped:  wt.Scraped,
			At:       t.FirstSeen.Unix(),
		})
		if len(out) >= liveFeedMax {
			break
		}
	}
	return out
}

func seedLiveFeed(ctx context.Context, st *store.Store, feed []wire.FeedItem, minVisible int) []wire.FeedItem {
	out := dedupeLiveFeed(feed, liveFeedMax)
	if st == nil || visibleFeedCount(out) >= minVisible {
		return out
	}
	recent, err := st.Recent(ctx, "", 25)
	if err != nil {
		return out
	}
	return mergeRecentIntoFeed(out, recent)
}

func (s *Server) seedLiveFeedCached(ctx context.Context, ready bool, feed []wire.FeedItem, minVisible int) []wire.FeedItem {
	out := dedupeLiveFeed(feed, liveFeedMax)
	if !ready || s.st == nil || visibleFeedCount(out) >= minVisible {
		return out
	}
	recent, err := s.recentVisibleCached(ctx, "", 25)
	if err != nil {
		return out
	}
	return mergeRecentIntoFeed(out, recent)
}

func renderLiveScreen(frame wire.Frame, ks wire.Keyspace, ownSlice int, fresh map[string]bool, firstFrame, plain bool, st ansiStyle) string {
	var b strings.Builder
	eol := ""
	if !plain {
		eol = "\x1b[K"
		if firstFrame {
			b.WriteString("\x1b[H\x1b[2J")
		} else {
			b.WriteString("\x1b[H")
		}
	}
	kpi := frame.KPI
	fmt.Fprintf(&b, "%s%sESTUDELY DHT OBSERVATORY · LIVE%s  (%s)%s\n", st.Bold, st.Blue, st.Reset, compactClock(time.Now()), eol)
	fmt.Fprintf(&b, "  Alive %-8s  Seen %-8s  QPS %-6.0f  Resp %3.0f%%   Torrents %-8s%s\n%s\n",
		formatCompactCount(float64(kpi.NodesAlive)),
		formatCompactCount(float64(kpi.NodesSeen)),
		kpi.QueriesPerSec,
		kpi.ResponseRate*100,
		formatCompactCount(float64(kpi.TorrentsInWindow)),
		eol, eol,
	)
	ringLines := drawBrailleRing(frame.Ring.Slices, ownSlice, ks.HotSlices, st)
	side := make([]string, 0, 18)
	qVals := make([]float64, len(frame.Spark.Queries))
	for i, p := range frame.Spark.Queries {
		qVals[i] = p.V
	}
	dVals := make([]float64, len(frame.Spark.Discovered))
	for i, p := range frame.Spark.Discovered {
		dVals[i] = p.V
	}
	side = append(side, st.Bold+"LIVE PULSE"+st.Reset)
	if len(qVals) > 0 {
		side = append(side, fmt.Sprintf("  QPS:  %s%s%s", st.Blue, sparkline(qVals, 24), st.Reset))
	}
	if len(dVals) > 0 {
		side = append(side, fmt.Sprintf("  DISC: %s%s%s", st.Rust, sparkline(dVals, 24), st.Reset))
	}
	if ks.Weather != "" {
		side = append(side, "  "+clipRunes(sanitizeTTY(ks.Weather), 40))
	}
	side = append(side, "", st.Bold+"LATEST TORRENTS"+st.Reset)
	shown := 0
	for _, it := range frame.Feed {
		if it.Masked || it.Category == wire.AdultCategory {
			continue
		}
		lead := "  "
		if fresh[it.Infohash] {
			lead = st.Bold + st.Rust + "▸ " + st.Reset
		}
		side = append(side, fmt.Sprintf("%s%-8s %s", lead, sanitizeTTY(it.Category), clipRunes(sanitizeTTY(it.Name), 30)))
		shown++
		if shown == liveFeedVisible {
			break
		}
	}
	lines := max(len(ringLines), len(side))
	for i := 0; i < lines; i++ {
		ringPart := strings.Repeat(" ", 36)
		if i < len(ringLines) {
			ringPart = ringLines[i]
		}
		right := ""
		if i < len(side) {
			right = "   " + side[i]
		}
		fmt.Fprintf(&b, "  %s%s%s\n", ringPart, right, eol)
	}
	b.WriteString(eol + "\n" + st.Dim + "  Ctrl-C to exit  ·  dht-tracker.esdy.cc/live" + st.Reset + eol + "\n")
	if !plain {
		b.WriteString("\x1b[J")
	}
	return b.String()
}

func (s *Server) handleTerminalLive(w http.ResponseWriter, r *http.Request) {
	st := paletteFor(r)
	plain := isPlainReq(r)
	once := isOnceReq(r)
	ownSlice := -1
	if src, ok := s.live.(interface{ OwnSlice() int }); ok {
		ownSlice = src.OwnSlice()
	}

	frame := s.liveFrameOnly()
	ks := s.cachedKeyspace()
	ready := s.cfg.Ready == nil || s.cfg.Ready()
	frame = mergeLiveFrame(wire.Frame{Type: "state"}, frame)
	frame.Feed = s.seedLiveFeedCached(r.Context(), ready, frame.Feed, liveFeedVisible)
	if once {
		writeText(w, "no-store", renderLiveScreen(frame, ks, ownSlice, nil, true, plain, st))
		return
	}

	release, ok := s.acquireTTYStream(visitorKey(r))
	if !ok {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many open terminal streams; slow down", http.StatusTooManyRequests)
		return
	}
	defer release()

	rc := initSSEHeaders(w)
	if !writeFlush(w, rc, renderLiveScreen(frame, ks, ownSlice, nil, true, plain, st)) {
		return
	}
	var ch <-chan []byte
	var unsub func()
	if s.hub != nil {
		ch, unsub = s.hub.subscribe()
		defer unsub()
	}
	deadline := time.NewTimer(ttyStreamMaxDuration)
	defer deadline.Stop()
	hb := time.NewTicker(time.Second)
	defer hb.Stop()
	lastSeed := time.Now()
	for {
		select {
		case <-s.shutdown:
			return
		case <-r.Context().Done():
			return
		case <-deadline.C:
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			var df wire.Frame
			if json.Unmarshal(b, &df) != nil {
				continue
			}
			prevRev := frame.FeedRevision
			var fresh map[string]bool
			if df.Type != "state" && df.FeedRevision == frame.FeedRevision && len(df.Feed) > 0 {
				fresh = make(map[string]bool, len(df.Feed))
				for _, it := range df.Feed {
					fresh[it.Infohash] = true
				}
			}
			frame = mergeLiveFrame(frame, df)
			if visibleFeedCount(frame.Feed) < liveFeedVisible && (df.FeedRevision != prevRev || time.Since(lastSeed) >= 30*time.Second) {
				frame.Feed = s.seedLiveFeedCached(r.Context(), ready, frame.Feed, liveFeedVisible)
				lastSeed = time.Now()
			}
			ks = s.cachedKeyspace()
			if !writeFlush(w, rc, renderLiveScreen(frame, ks, ownSlice, fresh, false, plain, st)) {
				return
			}
		case <-hb.C:
			if ch != nil {
				continue
			}
			prevRev := frame.FeedRevision
			snapFrame := s.liveFrameOnly()
			frame = mergeLiveFrame(frame, snapFrame)
			if visibleFeedCount(frame.Feed) < liveFeedVisible && (snapFrame.FeedRevision != prevRev || time.Since(lastSeed) >= 30*time.Second) {
				frame.Feed = s.seedLiveFeedCached(r.Context(), ready, frame.Feed, liveFeedVisible)
				lastSeed = time.Now()
			}
			ks = s.cachedKeyspace()
			if !writeFlush(w, rc, renderLiveScreen(frame, ks, ownSlice, nil, false, plain, st)) {
				return
			}
		}
	}
}

func seismoRow(frame wire.Frame, st ansiStyle) string {
	kpi := frame.KPI
	disc := 0.0
	if len(frame.Spark.Discovered) > 0 {
		disc = frame.Spark.Discovered[len(frame.Spark.Discovered)-1].V
	}
	return fmt.Sprintf("  %s%s%s | %sQPS%s %4.0f %s | %sDISC/s%s %3.0f %s | %sRESP%s %3.0f%% | %sFETCH/1H%s %5d\n",
		st.Dim, compactClock(time.Now()), st.Reset,
		st.Blue, st.Reset, kpi.QueriesPerSec, barMeter(kpi.QueriesPerSec/1200.0, 12),
		st.Rust, st.Reset, disc, barMeter(disc/80.0, 10),
		st.Green, st.Reset, kpi.ResponseRate*100,
		st.Dim, st.Reset, kpi.Funnel.Fetched,
	)
}

func (s *Server) handleTerminalSeismo(w http.ResponseWriter, r *http.Request) {
	st := paletteFor(r)
	once := isOnceReq(r)
	frame := s.liveFrameOnly()
	hdr := fmt.Sprintf("%s%sDHT SEISMOGRAPH TAPE%s  ·  Ctrl-C to detach\n", st.Bold, st.Blue, st.Reset)
	if once {
		writeText(w, "no-store", hdr+seismoRow(frame, st))
		return
	}

	release, ok := s.acquireTTYStream(visitorKey(r))
	if !ok {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many open terminal streams; slow down", http.StatusTooManyRequests)
		return
	}
	defer release()

	rc := initSSEHeaders(w)
	if !writeFlush(w, rc, hdr+seismoRow(frame, st)) {
		return
	}
	var ch <-chan []byte
	var unsub func()
	if s.hub != nil {
		ch, unsub = s.hub.subscribe()
		defer unsub()
	}
	deadline := time.NewTimer(ttyStreamMaxDuration)
	defer deadline.Stop()
	for {
		select {
		case <-s.shutdown:
			return
		case <-r.Context().Done():
			return
		case <-deadline.C:
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			var df wire.Frame
			if json.Unmarshal(b, &df) == nil {
				if !writeFlush(w, rc, seismoRow(df, st)) {
					return
				}
			}
		}
	}
}

func formatWireLine(f wire.WireFrame, st ansiStyle) string {
	dirCol := st.Cyan
	if f.Dir == "out" {
		dirCol = st.Rust
	}
	flags := ""
	if f.BEP42 {
		flags += " BEP42"
	}
	if f.BEP51 {
		flags += " BEP51"
	}
	rtt := ""
	if f.RTTMs > 0 {
		rtt = fmt.Sprintf(" %dms", f.RTTMs)
	}
	return fmt.Sprintf("  %s%s%s  %s%-3s%s  %s%-17s%s  %-2s  %-14s  slice %-3d (%s)%s%s\n",
		st.Dim, compactClock(time.Unix(f.At, 0)), st.Reset,
		dirCol, sanitizeTTY(strings.ToUpper(f.Dir)), st.Reset,
		st.Blue, sanitizeTTY(f.Method), st.Reset,
		sanitizeTTY(nonEmpty(f.Country, "--")), clipRunes(sanitizeTTY(nonEmpty(f.Client, "unknown")), 14),
		f.Slice, sanitizeTTY(f.Prefix), flags, rtt)
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (s *Server) handleTerminalWire(w http.ResponseWriter, r *http.Request) {
	m := r.URL.Query().Get("method")
	if !wireAllowedMethods[m] {
		bad(w, "unknown method filter")
		return
	}
	st := paletteFor(r)
	once := isOnceReq(r)
	hdr := fmt.Sprintf("%s%sKRPC ANONYMISED WIRE TELETYPE%s  (slices & top-byte prefixes only; zero IPs)\n", st.Bold, st.Blue, st.Reset)
	var frames []wire.WireFrame
	if src, ok := s.live.(interface {
		WireFrames(method string, limit int) []wire.WireFrame
	}); ok {
		frames = src.WireFrames(m, 15)
	}
	var init strings.Builder
	init.WriteString(hdr)
	for i := len(frames) - 1; i >= 0; i-- {
		init.WriteString(formatWireLine(frames[i], st))
	}
	if len(frames) == 0 && once {
		init.WriteString("  (waiting for KRPC frames)\n")
	}
	if once {
		writeText(w, "no-store", init.String())
		return
	}

	release, ok := s.acquireTTYStream(visitorKey(r))
	if !ok {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many open terminal streams; slow down", http.StatusTooManyRequests)
		return
	}
	defer release()

	rc := initSSEHeaders(w)
	if !writeFlush(w, rc, init.String()) {
		return
	}
	sub, ok := s.live.(interface {
		SubscribeWire() (<-chan wire.WireFrame, func())
	})
	if !ok {
		return
	}
	ch, unsub := sub.SubscribeWire()
	defer unsub()
	deadline := time.NewTimer(ttyStreamMaxDuration)
	defer deadline.Stop()
	hb := time.NewTicker(15 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-s.shutdown:
			return
		case <-r.Context().Done():
			return
		case <-deadline.C:
			return
		case f, ok := <-ch:
			if !ok {
				return
			}
			if m != "" && f.Method != m {
				continue
			}
			if !writeFlush(w, rc, formatWireLine(f, st)) {
				return
			}
		case <-hb.C:
			if !writeFlush(w, rc, "") {
				return
			}
		}
	}
}
