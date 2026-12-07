package api

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

type ansiStyle struct {
	Reset string
	Bold  string
	Dim   string
	Blue  string
	Rust  string
	Green string
	Cyan  string
}

func paletteFor(r *http.Request) ansiStyle {
	p := r.URL.Query().Get("plain")
	if p == "1" || strings.EqualFold(p, "true") {
		return ansiStyle{}
	}
	return ansiStyle{
		Reset: "\x1b[0m",
		Bold:  "\x1b[1m",
		Dim:   "\x1b[2m",
		Blue:  "\x1b[38;5;33m",
		Rust:  "\x1b[38;5;166m",
		Green: "\x1b[38;5;35m",
		Cyan:  "\x1b[38;5;37m",
	}
}

func isPlainReq(r *http.Request) bool {
	p := r.URL.Query().Get("plain")
	return p == "1" || strings.EqualFold(p, "true")
}

func isTerminalClient(r *http.Request) bool {
	ua := strings.ToLower(r.Header.Get("User-Agent"))
	for _, needle := range []string{"curl/", "wget/", "httpie/", "fetch/", "libfetch", "powershell", "xh/", "curlie", "lwp-request", "aria2/"} {
		if strings.Contains(ua, needle) {
			return true
		}
	}
	acc := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(acc, "text/plain") && !strings.Contains(acc, "text/html")
}

func parseTermWidth(r *http.Request, def int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("width"))
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 40 || n > 200 {
		return 0, false
	}
	return min(max(n, 60), 140), true
}

func utcStamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

// compactClock stays free of double-colon HH:MM:SS shapes so IPv6 tests never false-positive.
func compactClock(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("%02dh%02dm%02ds", u.Hour(), u.Minute(), u.Second())
}

func sparkline(vals []float64, width int) string {
	if len(vals) == 0 || width <= 0 {
		return ""
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	step := max(1, len(vals)/width)
	sample := make([]float64, 0, width)
	for i := len(vals) - 1; i >= 0 && len(sample) < width; i -= step {
		sample = append(sample, vals[i])
	}
	for i, j := 0, len(sample)-1; i < j; i, j = i+1, j-1 {
		sample[i], sample[j] = sample[j], sample[i]
	}
	lo, hi := sample[0], sample[0]
	for _, v := range sample {
		lo = min(lo, v)
		hi = max(hi, v)
	}
	var b strings.Builder
	span := hi - lo
	for _, v := range sample {
		idx := 0
		if span > 0 {
			idx = int(math.Round(((v - lo) / span) * float64(len(blocks)-1)))
			idx = min(max(idx, 0), len(blocks)-1)
		}
		b.WriteRune(blocks[idx])
	}
	return b.String()
}

func barMeter(frac float64, width int) string {
	frac = min(max(frac, 0), 1)
	fill := int(math.Round(frac * float64(width)))
	return strings.Repeat("█", fill) + strings.Repeat("░", max(0, width-fill))
}

func clipRunes(s string, maxLen int) string {
	if maxLen <= 0 || utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	r := []rune(s)
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

func boxRule(w int) string {
	return "─" + strings.Repeat("─", max(10, w-2))
}

func (s *Server) snapshotData() (wire.Frame, wire.Countries, wire.ASNs, wire.Ecosystem, wire.Keyspace) {
	var frame wire.Frame
	var co wire.Countries
	var asns wire.ASNs
	var eco wire.Ecosystem
	var ks wire.Keyspace
	if s.live != nil {
		_ = json.Unmarshal(s.live.LiveLiteJSON(), &frame)
		if src, ok := s.live.(interface{ CountriesJSON() []byte }); ok {
			_ = json.Unmarshal(src.CountriesJSON(), &co)
		}
		if src, ok := s.live.(interface{ ASNsJSON() []byte }); ok {
			_ = json.Unmarshal(src.ASNsJSON(), &asns)
		}
		if src, ok := s.live.(interface{ EcosystemJSON() []byte }); ok {
			_ = json.Unmarshal(src.EcosystemJSON(), &eco)
		}
		if src, ok := s.live.(interface{ KeyspaceJSON() []byte }); ok {
			_ = json.Unmarshal(src.KeyspaceJSON(), &ks)
		}
	}
	return frame, co, asns, eco, ks
}

func writeText(w http.ResponseWriter, cache string, body string) {
	writeTextStatus(w, http.StatusOK, cache, body)
}

// writeTextStatus sets headers before the status line, so error pages keep
// their Content-Type and Cache-Control.
func writeTextStatus(w http.ResponseWriter, code int, cache string, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	w.WriteHeader(code)
	w.Write([]byte(body))
}

func sanitizeTTY(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r == utf8.RuneError || r == '\u2028' || r == '\u2029':
			continue
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ttyCacheHeader(r *http.Request, dedicated string) string {
	p := r.URL.Path
	trimmed := strings.TrimPrefix(path.Clean(p), "/")
	if p == "/" || (!strings.HasPrefix(p, "/country/") && isTwoLetterCode(trimmed)) ||
		(!strings.HasPrefix(p, "/as/") && isASNShorthand(trimmed)) {
		return "no-store"
	}
	return dedicated
}

func (s *Server) writeCachedTTY(w http.ResponseWriter, r *http.Request, cache *ttlCache, key, cacheControl string, build func(context.Context) (string, error)) {
	body, err := cache.getBytes(r.Context(), key, func(ctx context.Context) ([]byte, error) {
		out, err := build(ctx)
		if err != nil {
			return nil, err
		}
		return []byte(out), nil
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	w.Write(body)
}

func (s *Server) handleTerminalHome(w http.ResponseWriter, r *http.Request) {
	width, ok := parseTermWidth(r, 80)
	if !ok {
		bad(w, "width must be 40-200")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	if r.URL.Path != "/" {
		w.Header().Add("Vary", "User-Agent")
		w.Header().Add("Vary", "Accept")
	}
	s.writeCachedTTY(w, r, s.termFast, fmt.Sprintf("home:%d:%t", width, plain), ttyCacheHeader(r, "public, max-age=2"), func(context.Context) (string, error) {
		frame, co, _, eco, ks := s.snapshotData()
		kpi := frame.KPI

		qVals := make([]float64, len(frame.Spark.Queries))
		for i, p := range frame.Spark.Queries {
			qVals[i] = p.V
		}
		dVals := make([]float64, len(frame.Spark.Discovered))
		for i, p := range frame.Spark.Discovered {
			dVals[i] = p.V
		}

		var b strings.Builder
		fmt.Fprintf(&b, "%s%sESTUDELY DHT OBSERVATORY%s  ·  BitTorrent Mainline DHT  ·  %s\n",
			st.Bold, st.Blue, st.Reset, utcStamp(time.Now()))
		fmt.Fprintf(&b, "%s%s%s\n", st.Dim, boxRule(width), st.Reset)
		fmt.Fprintf(&b, "  %sALIVE NODES:%s %-10s  %s48H SEEN:%s %-10s  %sQPS:%s %-8s  %sRESP:%s %.0f%%\n",
			st.Dim, st.Reset, formatCompactCount(float64(kpi.NodesAlive)),
			st.Dim, st.Reset, formatCompactCount(float64(kpi.NodesSeen)),
			st.Dim, st.Reset, fmt.Sprintf("%.0f/s", kpi.QueriesPerSec),
			st.Dim, st.Reset, kpi.ResponseRate*100)
		fmt.Fprintf(&b, "  %s48H TORRENTS:%s %-9s  %sINDEXED:%s %-10s  %sBEP42:%s %-6s  %sBEP51:%s %.1f%%\n",
			st.Dim, st.Reset, formatCompactCount(float64(kpi.TorrentsInWindow)),
			st.Dim, st.Reset, formatCompactBytes(kpi.BytesIndexed),
			st.Dim, st.Reset, fmt.Sprintf("%.1f%%", eco.BEP42Pct),
			st.Dim, st.Reset, eco.BEP51Pct)
		if len(qVals) > 1 {
			fmt.Fprintf(&b, "  %s2M QPS:%s  %s%s%s   %sDISC/S:%s %s%s%s\n",
				st.Dim, st.Reset, st.Blue, sparkline(qVals, 24), st.Reset,
				st.Dim, st.Reset, st.Rust, sparkline(dVals, 24), st.Reset)
		}
		if ks.Weather != "" {
			fmt.Fprintf(&b, "  %sWEATHER:%s %s (skew %d/100)\n", st.Dim, st.Reset, sanitizeTTY(ks.Weather), ks.SkewScore)
		}

		b.WriteString("\n" + st.Bold + "  TOP COUNTRIES" + st.Reset + strings.Repeat(" ", 22) + st.Bold + "CLIENT MIX" + st.Reset + "\n")
		coTot := max(int64(1), co.Total)
		ecoTot := max(int64(1), eco.Total)
		for i := 0; i < 5; i++ {
			left := fmt.Sprintf("  %-18s", "—")
			if i < len(co.Countries) {
				c := co.Countries[i]
				pct := 100 * float64(c.Count) / float64(coTot)
				left = fmt.Sprintf("  %s%-2s%s %s %6s (%4.1f%%)", st.Blue, sanitizeTTY(c.Key), st.Reset, barMeter(pct/100, 10), formatCompactCount(float64(c.Count)), pct)
			}
			right := ""
			if i < len(eco.Clients) {
				cl := eco.Clients[i]
				right = fmt.Sprintf("%s%-14s%s %s %5.1f%%", st.Cyan, clipRunes(sanitizeTTY(cl.Key), 14), st.Reset, barMeter(float64(cl.Count)/float64(ecoTot), 10), cl.SharePct)
			}
			fmt.Fprintf(&b, "%-36s   %s\n", left, right)
		}

		b.WriteString("\n" + st.Bold + "  LATEST UNMASKED TORRENTS" + st.Reset + "\n")
		shown := 0
		for _, it := range frame.Feed {
			if it.Masked || it.Category == wire.AdultCategory {
				continue
			}
			fmt.Fprintf(&b, "  %s%-8s%s %-*s %9s\n", st.Dim, sanitizeTTY(it.Category), st.Reset, max(20, width-28), clipRunes(sanitizeTTY(it.Name), max(20, width-28)), humanBytes(it.Size))
			shown++
			if shown == 5 {
				break
			}
		}
		if shown == 0 {
			b.WriteString("  (waiting for torrents)\n")
		}

		fmt.Fprintf(&b, "\n%sMore:%s curl dht-tracker.esdy.cc/help · /map · /ring · /live · /seismo · /wire · /oneline\n", st.Dim, st.Reset)
		return b.String(), nil
	})
}

func (s *Server) handleTerminalHelp(w http.ResponseWriter, r *http.Request) {
	st := paletteFor(r)
	var b strings.Builder
	fmt.Fprintf(&b, "%s%sESTUDELY DHT OBSERVATORY — TERMINAL EDITION (curl)%s\n\n", st.Bold, st.Blue, st.Reset)
	lines := [][2]string{
		{"GET / (or /txt)", "Live dashboard with KPIs, sparklines, countries, clients & feed"},
		{"GET /oneline", "Single compact line for tmux, Starship, waybar, or /etc/motd (?format=txt|json|tsv)"},
		{"GET /metrics.txt", "Prometheus text format metrics (aggregate counters/gauges, zero IPs)"},
		{"GET /ring", "High-res Unicode Braille 360-slice keyspace ring & anomaly weather"},
		{"GET /map", "Unicode Braille world map with live density & solar day/night terminator"},
		{"GET /country/DE", "Country dossier + top ISPs + client mix + 24h UTC activity curve"},
		{"GET /as/AS24940", "ISP / autonomous system breakdown (?plain=1 for pipes)"},
		{"GET /compare/DE/JP", "Side-by-side comparison of two countries or two ASNs"},
		{"GET /hash/<phrase>", "Client/server SHA-1 of any phrase placed onto its ring slice & node count"},
		{"GET /key/<40hex>", "Place an infohash on the ring & inspect guarding nodes / stored title"},
		{"GET /top  | /recent", "Top swarms or newest unmasked torrents (?cat=software&limit=20)"},
		{"GET /search/<query>", "Search the rolling 48h torrent index from your shell"},
		{"GET /live", "Streaming 1 Hz ANSI cockpit (curl -N https://dht-tracker.esdy.cc/live)"},
		{"GET /seismo", "Streaming vertical ink-drum telemetry tape (curl -N https://dht-tracker.esdy.cc/seismo)"},
		{"GET /wire", "Live anonymised KRPC frame tail -f (?method=get_peers&plain=1)"},
		{"GET /og.png | /og.svg", "Dynamic live Open Graph summary card (1200x630)"},
	}
	for _, row := range lines {
		fmt.Fprintf(&b, "  %s%-22s%s %s\n", st.Cyan, row[0], st.Reset, row[1])
	}
	b.WriteString("\n" + st.Bold + "FLAGS & TIPS" + st.Reset + "\n")
	b.WriteString("  ?plain=1       Strip ANSI colors for scripts, pipes & grep\n")
	b.WriteString("  ?width=100     Adjust layout width (60..140 columns)\n")
	b.WriteString("  ?once=1        Emit a single snapshot frame from /live, /seismo or /wire and exit\n")
	b.WriteString("  curl -s https://dht-tracker.esdy.cc/country/DE\n")
	b.WriteString("  curl -N https://dht-tracker.esdy.cc/wire?method=announce_peer\n")
	writeText(w, "public, max-age=300", b.String())
}

func (s *Server) handleTerminalOneline(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "txt"
	}
	if format != "txt" && format != "json" && format != "tsv" {
		bad(w, "format must be txt, json or tsv")
		return
	}
	plain := isPlainReq(r)
	key := fmt.Sprintf("oneline:%s:%t", format, plain)
	if format == "json" {
		s.serveCached(w, r, s.termFast, key, "public, max-age=2", func(context.Context) (any, error) {
			frame, co, _, eco, _ := s.snapshotData()
			kpi := frame.KPI
			topCountry := "—"
			if len(co.Countries) > 0 && co.Total > 0 {
				topCountry = sanitizeTTY(co.Countries[0].Key)
			}
			return map[string]any{
				"nodesAlive":    kpi.NodesAlive,
				"queriesPerSec": kpi.QueriesPerSec,
				"responseRate":  kpi.ResponseRate,
				"bep51Pct":      eco.BEP51Pct,
				"bep42Pct":      eco.BEP42Pct,
				"topCountry":    topCountry,
			}, nil
		})
		return
	}
	st := paletteFor(r)
	s.writeCachedTTY(w, r, s.termFast, key, "public, max-age=2", func(context.Context) (string, error) {
		frame, co, _, eco, _ := s.snapshotData()
		kpi := frame.KPI
		topCountry := "—"
		topShare := 0.0
		if len(co.Countries) > 0 && co.Total > 0 {
			topCountry = sanitizeTTY(co.Countries[0].Key)
			topShare = 100 * float64(co.Countries[0].Count) / float64(co.Total)
		}
		if format == "tsv" {
			return fmt.Sprintf("%d\t%.1f\t%.1f\t%.1f\t%.1f\t%s\n",
				kpi.NodesAlive, kpi.QueriesPerSec, kpi.ResponseRate*100, eco.BEP51Pct, eco.BEP42Pct, topCountry), nil
		}
		return fmt.Sprintf("%sDHT%s %s alive · %.0f q/s · %.0f%% ok · %.1f%% BEP51 · %s %.0f%%\n",
			st.Bold+st.Blue, st.Reset,
			formatCompactCount(float64(kpi.NodesAlive)), kpi.QueriesPerSec, kpi.ResponseRate*100, eco.BEP51Pct, topCountry, topShare), nil
	})
}

func (s *Server) handleMetricsTxt(w http.ResponseWriter, r *http.Request) {
	body, err := s.term.getBytes(r.Context(), "metrics.txt", func(context.Context) ([]byte, error) {
		frame, co, _, eco, ks := s.snapshotData()
		kpi := frame.KPI
		var b strings.Builder
		metric := func(name, help, typ string, val string) {
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s %s\n", name, help, name, typ, name, val)
		}
		metric("dht_nodes_alive", "DHT nodes seen within the alive window.", "gauge", strconv.Itoa(kpi.NodesAlive))
		metric("dht_nodes_seen_48h", "Distinct DHT nodes seen in the 48h window.", "gauge", strconv.Itoa(kpi.NodesSeen))
		metric("dht_torrents_window", "Torrents indexed in the rolling 48h window.", "gauge", strconv.Itoa(kpi.TorrentsInWindow))
		metric("dht_bytes_indexed", "Total bytes across indexed torrents in the 48h window.", "gauge", strconv.FormatInt(kpi.BytesIndexed, 10))
		metric("dht_queries_per_sec", "Outbound KRPC queries per second.", "gauge", fmt.Sprintf("%.2f", kpi.QueriesPerSec))
		metric("dht_response_rate", "Fraction of outbound queries answered (60s rolling).", "gauge", fmt.Sprintf("%.4f", kpi.ResponseRate))
		metric("dht_bep42_pct", "Percentage of alive nodes using BEP 42 IP-derived IDs.", "gauge", fmt.Sprintf("%.2f", eco.BEP42Pct))
		metric("dht_bep51_pct", "Percentage of alive nodes answering BEP 51 sample_infohashes.", "gauge", fmt.Sprintf("%.2f", eco.BEP51Pct))
		metric("dht_keyspace_skew_score", "Keyspace uniformity skew score (0=uniform, 100=skewed).", "gauge", strconv.Itoa(ks.SkewScore))
		if len(co.Countries) > 0 {
			b.WriteString("# HELP dht_country_nodes Alive DHT nodes per country (top 15, >=5 floor).\n# TYPE dht_country_nodes gauge\n")
			for i := 0; i < len(co.Countries) && i < 15; i++ {
				c := co.Countries[i]
				fmt.Fprintf(&b, "dht_country_nodes{country=%q} %d\n", sanitizeTTY(c.Key), c.Count)
			}
		}
		return []byte(b.String()), nil
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Write(body)
}

// brailleCanvas renders 2x4 subpixel dots per Unicode Braille rune (U+2800).
type brailleCanvas struct {
	cols, rows int
	bits       []uint8
	tags       []uint8 // 0=none, 1=ink, 2=blue, 3=rust
}

func newBraille(cols, rows int) *brailleCanvas {
	n := cols * rows
	return &brailleCanvas{cols: cols, rows: rows, bits: make([]uint8, n), tags: make([]uint8, n)}
}

var brailleDot = [4][2]uint8{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

func (c *brailleCanvas) set(px, py int, tag uint8) {
	if px < 0 || py < 0 || px >= c.cols*2 || py >= c.rows*4 {
		return
	}
	cx, cy := px/2, py/4
	idx := cy*c.cols + cx
	c.bits[idx] |= brailleDot[py%4][px%2]
	if tag > c.tags[idx] {
		c.tags[idx] = tag
	}
}

func (c *brailleCanvas) renderLines(st ansiStyle) []string {
	lines := make([]string, c.rows)
	for y := 0; y < c.rows; y++ {
		var b strings.Builder
		var cur uint8
		for x := 0; x < c.cols; x++ {
			idx := y*c.cols + x
			r := rune(0x2800 + int(c.bits[idx]))
			tag := c.tags[idx]
			if st.Reset != "" && tag != cur {
				if cur != 0 {
					b.WriteString(st.Reset)
				}
				switch tag {
				case 2:
					b.WriteString(st.Blue)
				case 3:
					b.WriteString(st.Rust)
				}
				cur = tag
			}
			b.WriteRune(r)
		}
		if st.Reset != "" && cur != 0 {
			b.WriteString(st.Reset)
		}
		lines[y] = b.String()
	}
	return lines
}

func drawBrailleRing(slices []int, highlightSlice int, hot []int, st ansiStyle) []string {
	cols, rows := 36, 18
	c := newBraille(cols, rows)
	wpx, hpx := float64(cols*2), float64(rows*4)
	cx, cy := (wpx-1)/2, (hpx-1)/2
	rBase := min(cx, cy) * 0.62
	maxAmp := min(cx, cy) * 0.34
	hotSet := map[int]bool{}
	for _, s := range hot {
		hotSet[s] = true
	}
	for s := 0; s < 360; s++ {
		ang := -math.Pi/2 + (2*math.Pi*float64(s))/360.0
		v := 0.0
		if s < len(slices) {
			v = float64(slices[s]) / 255.0
		}
		outer := rBase + 1 + v*maxAmp
		var tag uint8 = 1
		if s == highlightSlice || (highlightSlice >= 0 && absDiff(s, highlightSlice) <= 2) {
			tag = 3
			outer = max(outer, rBase+maxAmp*0.9)
		} else if hotSet[s] {
			tag = 2
		}
		for r := rBase; r <= outer; r += 0.8 {
			c.set(int(math.Round(cx+r*math.Cos(ang))), int(math.Round(cy+r*math.Sin(ang))), tag)
		}
		c.set(int(math.Round(cx+rBase*math.Cos(ang))), int(math.Round(cy+rBase*math.Sin(ang))), 1)
	}
	return c.renderLines(st)
}

func absDiff(a, b int) int {
	d := a - b
	if d < 0 {
		d = -d
	}
	if d > 180 {
		d = 360 - d
	}
	return d
}

func (s *Server) handleTerminalRing(w http.ResponseWriter, r *http.Request) {
	st := paletteFor(r)
	plain := isPlainReq(r)
	s.writeCachedTTY(w, r, s.term, fmt.Sprintf("ring:%t", plain), "public, max-age=10", func(context.Context) (string, error) {
		frame := s.liveFrameOnly()
		ks := s.cachedKeyspace()
		ownSlice := -1
		if src, ok := s.live.(interface{ OwnSlice() int }); ok {
			ownSlice = src.OwnSlice()
		}
		ringLines := drawBrailleRing(frame.Ring.Slices, ownSlice, ks.HotSlices, st)
		var b strings.Builder
		fmt.Fprintf(&b, "%s%sKEYSPACE RING (360 SLICES · 0x00 TOP · 0x80 BOTTOM)%s  %s\n", st.Bold, st.Blue, st.Reset, utcStamp(time.Now()))
		fmt.Fprintf(&b, "                  %s0x00..%s\n", st.Dim, st.Reset)
		side := []string{
			fmt.Sprintf("%sNODES PLACED:%s %s", st.Dim, st.Reset, formatCompactCount(float64(ks.Total))),
			fmt.Sprintf("%sSLICE MEAN:%s %.1f", st.Dim, st.Reset, ks.Mean),
			fmt.Sprintf("%sSKEW SCORE:%s %d/100 (CV %.2f)", st.Dim, st.Reset, ks.SkewScore, ks.CV),
			fmt.Sprintf("%sWEATHER:%s %s", st.Dim, st.Reset, sanitizeTTY(ks.Weather)),
		}
		if ownSlice >= 0 {
			side = append(side, fmt.Sprintf("%sCRAWLER SLICE:%s %d (0x%02x..)", st.Rust, st.Reset, ownSlice, (ownSlice*256)/360))
		}
		if len(ks.Anomalies) > 0 {
			side = append(side, st.Bold+"HOT SLICES:"+st.Reset)
			for i := 0; i < len(ks.Anomalies) && i < 4; i++ {
				an := ks.Anomalies[i]
				side = append(side, fmt.Sprintf("  %s0x%02x%s slice %-3d (%d nodes · +%.1fσ)", st.Blue, (an.Slice*256)/360, st.Reset, an.Slice, an.Nodes, an.ZScore))
			}
		}
		for i, line := range ringLines {
			info := ""
			if i-2 >= 0 && i-2 < len(side) {
				info = "   " + side[i-2]
			}
			fmt.Fprintf(&b, "  %s%s\n", line, info)
		}
		fmt.Fprintf(&b, "                  %s0x80..%s\n", st.Dim, st.Reset)
		return b.String(), nil
	})
}

func (s *Server) countryHourly(ctx context.Context, iso string) []float64 {
	if s.st == nil {
		return nil
	}
	b, err := s.agg.get(ctx, "country_hourly", func(bctx context.Context) (any, error) {
		rows, err := s.st.SampledSnapshots(bctx, time.Now().Add(-48*time.Hour), historyEvery)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return map[string][]float64{}, nil
		}
		sums := map[string]*[24]float64{}
		var cnts [24]int
		for _, row := range rows {
			var snap struct {
				Countries []wire.Bucket `json:"countries"`
			}
			if json.Unmarshal(row.Data, &snap) != nil {
				continue
			}
			hr := time.Unix(row.At, 0).UTC().Hour()
			for _, c := range snap.Countries {
				key := strings.ToUpper(c.Key)
				arr := sums[key]
				if arr == nil {
					arr = &[24]float64{}
					sums[key] = arr
				}
				arr[hr] += float64(c.Count)
			}
			cnts[hr]++
		}
		out := make(map[string][]float64, len(sums))
		for key, arr := range sums {
			avgs := make([]float64, 24)
			for h := 0; h < 24; h++ {
				if cnts[h] > 0 {
					avgs[h] = arr[h] / float64(cnts[h])
				}
			}
			out[key] = avgs
		}
		return out, nil
	})
	if err != nil {
		return nil
	}
	var all map[string][]float64
	if json.Unmarshal(b, &all) != nil {
		return nil
	}
	return all[strings.ToUpper(iso)]
}

func (s *Server) handleTerminalCountry(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
		bad(w, "country code must be 2 letters, e.g. DE")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	body, err := s.term.getBytes(r.Context(), fmt.Sprintf("country:%s:%t", code, plain), func(ctx context.Context) ([]byte, error) {
		_, co, _, _, _ := s.snapshotData()
		var match *wire.CountryInfo
		for i := range co.Countries {
			if strings.EqualFold(co.Countries[i].Key, code) {
				match = &co.Countries[i]
				break
			}
		}
		if match == nil {
			return nil, errNotFound
		}
		tot := max(int64(1), co.Total)
		cnt := max(int64(1), match.Count)
		label := sanitizeTTY(match.Label)
		if label == "" {
			label = code
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s%s%s (%s)%s  ·  Snapshot %s\n", st.Bold, st.Blue, label, code, st.Reset, utcStamp(time.Unix(co.At, 0)))
		fmt.Fprintf(&b, "%s\n", boxRule(72))
		fmt.Fprintf(&b, "  Alive nodes:   %s%s%s (%.1f%% of network)\n", st.Bold, formatCompactCount(float64(match.Count)), st.Reset, 100*float64(match.Count)/float64(tot))
		fmt.Fprintf(&b, "  Hosting/Res:   %.1f%% hosting · %.1f%% residential\n", 100*float64(match.Hosting)/float64(cnt), 100*float64(match.Residential)/float64(cnt))
		fmt.Fprintf(&b, "  Protocol flags: BEP 42 %s%.1f%%%s · BEP 51 %s%.1f%%%s\n", st.Blue, match.BEP42Pct, st.Reset, st.Rust, match.BEP51Pct, st.Reset)
		if avgs := s.countryHourly(ctx, code); len(avgs) > 0 {
			fmt.Fprintf(&b, "  24h UTC curve: %s%s%s  (00h -> 23h UTC)\n", st.Blue, sparkline(avgs, 24), st.Reset)
		}
		b.WriteString("\n  " + st.Bold + "TOP NETWORKS (ASNs)" + st.Reset + "\n")
		for i := 0; i < len(match.ASNs) && i < 6; i++ {
			a := match.ASNs[i]
			name := sanitizeTTY(a.Key)
			if a.Label != "" {
				name += " " + sanitizeTTY(a.Label)
			}
			fmt.Fprintf(&b, "    %-38s %7s (%4.1f%%)\n", clipRunes(name, 38), formatCompactCount(float64(a.Count)), 100*float64(a.Count)/float64(cnt))
		}
		b.WriteString("\n  " + st.Bold + "CLIENT SOFTWARE" + st.Reset + "\n")
		for i := 0; i < len(match.Clients) && i < 6; i++ {
			c := match.Clients[i]
			fmt.Fprintf(&b, "    %-26s %s %7s (%4.1f%%)\n", clipRunes(sanitizeTTY(c.Key), 26), barMeter(float64(c.Count)/float64(cnt), 10), formatCompactCount(float64(c.Count)), 100*float64(c.Count)/float64(cnt))
		}
		return []byte(b.String()), nil
	})
	if errors.Is(err, errNotFound) {
		writeTextStatus(w, http.StatusNotFound, "no-store", fmt.Sprintf("No country details for %s (minimum 5 alive nodes required).\n", sanitizeTTY(code)))
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", ttyCacheHeader(r, "public, max-age=60"))
	w.Write(body)
}

func (s *Server) handleTerminalAS(w http.ResponseWriter, r *http.Request) {
	raw := strings.ToUpper(strings.TrimSpace(r.PathValue("asn")))
	if strings.TrimPrefix(raw, "AS") == raw {
		raw = "AS" + raw
	}
	num := strings.TrimPrefix(raw, "AS")
	if num == "" || len(num) > 10 {
		bad(w, "asn must be AS<digits>")
		return
	}
	for _, ch := range num {
		if ch < '0' || ch > '9' {
			bad(w, "asn must be AS<digits>")
			return
		}
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	body, err := s.term.getBytes(r.Context(), fmt.Sprintf("as:%s:%t", raw, plain), func(context.Context) ([]byte, error) {
		_, _, asns, _, _ := s.snapshotData()
		var match *wire.ASInfo
		for i := range asns.ASNs {
			if strings.EqualFold(asns.ASNs[i].Key, raw) {
				match = &asns.ASNs[i]
				break
			}
		}
		if match == nil {
			return nil, errNotFound
		}
		tot := max(int64(1), asns.Total)
		cnt := max(int64(1), match.Count)
		kind := "Residential / ISP"
		if match.Hosting {
			kind = "Hosting / Cloud / Seedbox"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s%s%s · %s%s\n", st.Bold, st.Blue, sanitizeTTY(match.Key), sanitizeTTY(match.Org), st.Reset)
		fmt.Fprintf(&b, "%s\n", boxRule(72))
		fmt.Fprintf(&b, "  Alive nodes: %s%s%s (%.1f%% of known ASNs) · %s\n", st.Bold, formatCompactCount(float64(match.Count)), st.Reset, 100*float64(match.Count)/float64(tot), kind)
		b.WriteString("\n  " + st.Bold + "COUNTRIES" + st.Reset + "\n")
		for i := 0; i < len(match.Countries) && i < 6; i++ {
			c := match.Countries[i]
			lbl := sanitizeTTY(c.Key)
			if c.Label != "" {
				lbl += " " + sanitizeTTY(c.Label)
			}
			fmt.Fprintf(&b, "    %-28s %7s (%4.1f%%)\n", clipRunes(lbl, 28), formatCompactCount(float64(c.Count)), 100*float64(c.Count)/float64(cnt))
		}
		b.WriteString("\n  " + st.Bold + "CLIENTS" + st.Reset + "\n")
		for i := 0; i < len(match.Clients) && i < 6; i++ {
			c := match.Clients[i]
			fmt.Fprintf(&b, "    %-26s %s %7s (%4.1f%%)\n", clipRunes(sanitizeTTY(c.Key), 26), barMeter(float64(c.Count)/float64(cnt), 10), formatCompactCount(float64(c.Count)), 100*float64(c.Count)/float64(cnt))
		}
		return []byte(b.String()), nil
	})
	if errors.Is(err, errNotFound) {
		writeTextStatus(w, http.StatusNotFound, "no-store", fmt.Sprintf("No details for %s (only the busiest networks appear).\n", sanitizeTTY(raw)))
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", ttyCacheHeader(r, "public, max-age=60"))
	w.Write(body)
}

func (s *Server) handleTerminalCompare(w http.ResponseWriter, r *http.Request) {
	a := sanitizeTTY(strings.ToUpper(strings.TrimSpace(r.PathValue("a"))))
	bCode := sanitizeTTY(strings.ToUpper(strings.TrimSpace(r.PathValue("b"))))
	if a == "" || bCode == "" || len(a) > 16 || len(bCode) > 16 {
		bad(w, "provide two country codes or two ASNs")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	body, err := s.term.getBytes(r.Context(), fmt.Sprintf("compare:%s:%s:%t", a, bCode, plain), func(ctx context.Context) ([]byte, error) {
		_, co, asns, _, _ := s.snapshotData()
		var buf strings.Builder
		if strings.HasPrefix(a, "AS") || strings.HasPrefix(bCode, "AS") {
			findAS := func(id string) *wire.ASInfo {
				if !strings.HasPrefix(id, "AS") {
					id = "AS" + id
				}
				for i := range asns.ASNs {
					if strings.EqualFold(asns.ASNs[i].Key, id) {
						return &asns.ASNs[i]
					}
				}
				return nil
			}
			aa, bb := findAS(a), findAS(bCode)
			if aa == nil || bb == nil {
				return nil, &notFoundMsgErr{msg: fmt.Sprintf("Could not compare %s vs %s (need both in busiest ASNs).\n", a, bCode)}
			}
			fmt.Fprintf(&buf, "%sCOMPARE%s  %s%s (%s)%s  vs  %s%s (%s)%s\n%s\n",
				st.Bold, st.Reset, st.Blue, sanitizeTTY(aa.Key), clipRunes(sanitizeTTY(aa.Org), 20), st.Reset,
				st.Rust, sanitizeTTY(bb.Key), clipRunes(sanitizeTTY(bb.Org), 20), st.Reset, boxRule(74))
			row := func(k, l, r string) { fmt.Fprintf(&buf, "  %-18s  %-24s  %-24s\n", k, l, r) }
			row("Alive nodes", formatCompactCount(float64(aa.Count)), formatCompactCount(float64(bb.Count)))
			row("Network type", map[bool]string{true: "Hosting", false: "Residential"}[aa.Hosting], map[bool]string{true: "Hosting", false: "Residential"}[bb.Hosting])
			topK := func(bs []wire.Bucket) string {
				if len(bs) == 0 {
					return "—"
				}
				return sanitizeTTY(bs[0].Key)
			}
			row("Top country", topK(aa.Countries), topK(bb.Countries))
			row("Top client", topK(aa.Clients), topK(bb.Clients))
			return []byte(buf.String()), nil
		}

		findC := func(code string) *wire.CountryInfo {
			for i := range co.Countries {
				if strings.EqualFold(co.Countries[i].Key, code) {
					return &co.Countries[i]
				}
			}
			return nil
		}
		ca, cb := findC(a), findC(bCode)
		if ca == nil || cb == nil {
			return nil, &notFoundMsgErr{msg: fmt.Sprintf("Could not compare %s vs %s (both need >=5 alive nodes).\n", a, bCode)}
		}
		tot := max(int64(1), co.Total)
		fmt.Fprintf(&buf, "%sCOUNTRY DUEL%s  %s%s %s%s  vs  %s%s %s%s\n%s\n",
			st.Bold, st.Reset, st.Blue, sanitizeTTY(ca.Key), sanitizeTTY(ca.Label), st.Reset, st.Rust, sanitizeTTY(cb.Key), sanitizeTTY(cb.Label), st.Reset, boxRule(74))
		row := func(k, l, r string) { fmt.Fprintf(&buf, "  %-18s  %-24s  %-24s\n", k, l, r) }
		row("Alive nodes", formatCompactCount(float64(ca.Count)), formatCompactCount(float64(cb.Count)))
		row("Network share", fmt.Sprintf("%.1f%%", 100*float64(ca.Count)/float64(tot)), fmt.Sprintf("%.1f%%", 100*float64(cb.Count)/float64(tot)))
		row("Hosting share", fmt.Sprintf("%.1f%%", 100*float64(ca.Hosting)/float64(max(int64(1), ca.Count))), fmt.Sprintf("%.1f%%", 100*float64(cb.Hosting)/float64(max(int64(1), cb.Count))))
		row("BEP 42 compliance", fmt.Sprintf("%.1f%%", ca.BEP42Pct), fmt.Sprintf("%.1f%%", cb.BEP42Pct))
		row("BEP 51 indexing", fmt.Sprintf("%.1f%%", ca.BEP51Pct), fmt.Sprintf("%.1f%%", cb.BEP51Pct))
		topC := func(c *wire.CountryInfo) string {
			if len(c.Clients) == 0 {
				return "—"
			}
			return sanitizeTTY(c.Clients[0].Key)
		}
		row("Top client", topC(ca), topC(cb))
		if avgsA, avgsB := s.countryHourly(ctx, ca.Key), s.countryHourly(ctx, cb.Key); len(avgsA) > 0 || len(avgsB) > 0 {
			buf.WriteString("\n  " + st.Bold + "24H UTC CIRCADIAN RHYTHM (00h -> 23h UTC)" + st.Reset + "\n")
			fmt.Fprintf(&buf, "    %s%-4s%s  %s%s%s\n", st.Blue, sanitizeTTY(ca.Key), st.Reset, st.Blue, sparkline(avgsA, 24), st.Reset)
			fmt.Fprintf(&buf, "    %s%-4s%s  %s%s%s\n", st.Rust, sanitizeTTY(cb.Key), st.Reset, st.Rust, sparkline(avgsB, 24), st.Reset)
		}
		return []byte(buf.String()), nil
	})
	var nf *notFoundMsgErr
	if errors.As(err, &nf) {
		writeTextStatus(w, http.StatusNotFound, "no-store", nf.msg)
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(body)
}

type notFoundMsgErr struct{ msg string }

func (e *notFoundMsgErr) Error() string { return e.msg }

func (s *Server) renderKeyPlacement(w http.ResponseWriter, r *http.Request, heading string, ih krpc.ID, frame wire.Frame, ks wire.Keyspace) {
	st := paletteFor(r)
	slice := krpc.RingSlice(ih)
	ringLines := drawBrailleRing(frame.Ring.Slices, slice, ks.HotSlices, st)

	sliceNodes, hoodNodes := 0, 0
	if len(ks.Nodes) == 360 {
		sliceNodes = ks.Nodes[slice]
		for d := -2; d <= 2; d++ {
			idx := (slice + d + 360) % 360
			hoodNodes += ks.Nodes[idx]
		}
	}
	storedLine := "Stored in 48h window: no"
	if s.st != nil {
		if t, err := s.st.Get(r.Context(), ih); err == nil && t != nil {
			wt := wire.FromTorrent(*t, false)
			if wt.Masked {
				storedLine = "Stored in 48h window: yes (title masked)"
			} else {
				storedLine = fmt.Sprintf("Stored in 48h window: yes — %s (%s)", sanitizeTTY(wt.Name), humanBytes(wt.Size))
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s%sKEYSPACE SPECIMEN · %s%s\n", st.Bold, st.Blue, sanitizeTTY(heading), st.Reset)
	side := []string{
		fmt.Sprintf("%sSHA-1:%s %s", st.Dim, st.Reset, ih.String()),
		fmt.Sprintf("%sSLICE:%s %s%d of 360%s (prefix 0x%02x..)", st.Dim, st.Reset, st.Rust, slice, st.Reset, ih[0]),
		fmt.Sprintf("%sIN SLICE:%s %d alive nodes", st.Dim, st.Reset, sliceNodes),
		fmt.Sprintf("%s±2 SLICES:%s %d alive nodes", st.Dim, st.Reset, hoodNodes),
		storedLine,
	}
	for i, line := range ringLines {
		info := ""
		if i-2 >= 0 && i-2 < len(side) {
			info = "   " + side[i-2]
		}
		fmt.Fprintf(&b, "  %s%s\n", line, info)
	}
	writeText(w, "public, max-age=10", b.String())
}

func (s *Server) handleTerminalHash(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("text")
	decoded, err := url.PathUnescape(raw)
	if err == nil {
		decoded = strings.ReplaceAll(decoded, "+", " ")
	} else {
		decoded = raw
	}
	decoded = strings.TrimSpace(decoded)
	if decoded == "" || len(decoded) > 256 {
		bad(w, "phrase must be 1-256 characters")
		return
	}
	sum := sha1.Sum([]byte(decoded))
	var ih krpc.ID
	copy(ih[:], sum[:])
	frame := s.liveFrameOnly()
	ks := s.cachedKeyspace()
	s.renderKeyPlacement(w, r, fmt.Sprintf("“%s”", clipRunes(sanitizeTTY(decoded), 40)), ih, frame, ks)
}

func (s *Server) handleTerminalKey(w http.ResponseWriter, r *http.Request) {
	hexStr := strings.ToLower(strings.TrimSpace(r.PathValue("hex")))
	raw, err := hex.DecodeString(hexStr)
	if err != nil || len(raw) != 20 {
		bad(w, "key must be 40 hex characters")
		return
	}
	var ih krpc.ID
	copy(ih[:], raw)
	frame := s.liveFrameOnly()
	ks := s.cachedKeyspace()
	s.renderKeyPlacement(w, r, "0x"+hexStr[:8]+"…", ih, frame, ks)
}

func formatTorrentTable(width int, st ansiStyle, title string, ts []store.Torrent) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s%s%s\n%s\n", st.Bold, st.Blue, sanitizeTTY(title), st.Reset, boxRule(width))
	shown := 0
	nameW := max(24, width-36)
	for _, t := range ts {
		wt := wire.FromTorrent(t, false)
		if wt.Masked || wt.Category == wire.AdultCategory {
			continue
		}
		sw := "   —"
		if wt.Scraped {
			sw = fmt.Sprintf("%4d", wt.Seeders)
		}
		fmt.Fprintf(&b, "  %s%-8s%s  %-*s  %8s  %sS\n",
			st.Dim, sanitizeTTY(wt.Category), st.Reset, nameW, clipRunes(sanitizeTTY(wt.Name), nameW), humanBytes(wt.Size), sw)
		shown++
	}
	if shown == 0 {
		b.WriteString("  (nothing matching)\n")
	}
	return b.String()
}

func filterVisibleTorrents(ts []store.Torrent) []store.Torrent {
	out := make([]store.Torrent, 0, len(ts))
	for _, t := range ts {
		wt := wire.FromTorrent(t, false)
		if wt.Masked || wt.Category == wire.AdultCategory {
			continue
		}
		out = append(out, t)
	}
	return out
}

func (s *Server) writeTorrentTable(w http.ResponseWriter, r *http.Request, cacheControl, title string, ts []store.Torrent) {
	width, ok := parseTermWidth(r, 80)
	if !ok {
		bad(w, "width must be 40-200")
		return
	}
	writeText(w, cacheControl, formatTorrentTable(width, paletteFor(r), title, ts))
}

func (s *Server) handleTerminalTop(w http.ResponseWriter, r *http.Request) {
	limit, ok := intParam(r, "limit", 20, 50)
	width, wOk := parseTermWidth(r, 80)
	if !ok || !wOk {
		bad(w, "bad limit or width")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	s.writeCachedTTY(w, r, s.term, fmt.Sprintf("top:%d:%d:%t", limit, width, plain), "public, max-age=30", func(ctx context.Context) (string, error) {
		ts, err := s.st.Top(ctx, limit*2)
		if err != nil {
			return "", err
		}
		vis := filterVisibleTorrents(ts)
		if len(vis) > limit {
			vis = vis[:limit]
		}
		return formatTorrentTable(width, st, "TOP SWARMS (48H)", vis), nil
	})
}

func (s *Server) handleTerminalRecent(w http.ResponseWriter, r *http.Request) {
	limit, ok := intParam(r, "limit", 20, 50)
	width, wOk := parseTermWidth(r, 80)
	cat := r.URL.Query().Get("cat")
	if !ok || !wOk || !categories[cat] {
		bad(w, "bad limit, width or cat")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available here")
		return
	}
	st := paletteFor(r)
	plain := isPlainReq(r)
	title := "RECENT TORRENTS"
	if cat != "" {
		title += " · " + strings.ToUpper(cat)
	}
	s.writeCachedTTY(w, r, s.term, fmt.Sprintf("recent:%s:%d:%d:%t", cat, limit, width, plain), "public, max-age=30", func(ctx context.Context) (string, error) {
		ts, err := s.st.RecentVisible(ctx, cat, limit*3)
		if err != nil {
			return "", err
		}
		vis := filterVisibleTorrents(ts)
		if len(vis) > limit {
			vis = vis[:limit]
		}
		return formatTorrentTable(width, st, title, vis), nil
	})
}

func (s *Server) handleTerminalSearch(w http.ResponseWriter, r *http.Request) {
	rawQ := r.PathValue("query")
	q, err := url.PathUnescape(rawQ)
	if err != nil {
		q = rawQ
	}
	q = strings.TrimSpace(strings.ReplaceAll(q, "+", " "))
	cat := r.URL.Query().Get("cat")
	limit, ok := intParam(r, "limit", 20, 50)
	if !ok || !categories[cat] || len(q) == 0 || badQuery(q) {
		bad(w, "invalid query, cat or limit")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available here")
		return
	}
	ts, allowed := s.runSearch(w, r, store.SearchOpts{Query: q, Category: cat, Limit: limit * 4})
	if !allowed {
		return
	}
	vis := filterVisibleTorrents(ts)
	sort.SliceStable(vis, func(i, j int) bool { return vis[i].Seeders > vis[j].Seeders })
	if len(vis) > limit {
		vis = vis[:limit]
	}
	s.writeTorrentTable(w, r, "public, max-age=30", fmt.Sprintf("SEARCH: %s", clipRunes(sanitizeTTY(q), 60)), vis)
}
