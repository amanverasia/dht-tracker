package api

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/traffic"
)

// Traffic groups. The set is fixed so aggregate keys stay bounded.
const (
	groupPage     = "page"     // the HTML app (browser page loads)
	groupStatic   = "static"   // bundled assets, icons, robots.txt…
	groupLivePoll = "livepoll" // /api/live polling fallback
	groupAPI      = "api"
	groupSearch   = "search"
	groupFeeds    = "feeds"
	groupCards    = "cards" // OG images, badge, /embed
	groupTerminal = "terminal"
	groupStream   = "stream" // /live, /seismo, /wire
	groupWS       = "ws"
	groupMetrics  = "metrics"
	groupHealth   = "health"
	groupAdmin    = "admin"
	groupOther    = "other"
)

var terminalPaths = map[string]bool{"/txt": true, "/help": true, "/oneline": true, "/ring": true, "/map": true, "/top": true, "/recent": true}

var terminalPrefixes = []string{"/country/", "/as/", "/compare/", "/hash/", "/key/"}

// trafficGroup names a request's group from its path alone (it runs before
// routing) and says whether it is long-lived.
func trafficGroup(r *http.Request) (string, bool) {
	p := r.URL.Path
	switch {
	case p == "/ws":
		return groupWS, true
	case p == "/live" || p == "/seismo" || p == "/wire":
		return groupStream, true
	case p == "/api/live":
		return groupLivePoll, false
	case p == "/api/search" || strings.HasPrefix(p, "/search/"):
		return groupSearch, false
	case strings.HasPrefix(p, "/api/"):
		return groupAPI, false
	case strings.HasPrefix(p, "/feeds/"):
		return groupFeeds, false
	case p == "/og.png" || p == "/og.svg" || p == "/badge.svg" || p == embedPath:
		return groupCards, false
	case p == "/metrics.txt":
		return groupMetrics, false
	case p == "/healthz":
		return groupHealth, false
	case p == "/admin" || strings.HasPrefix(p, "/admin/"):
		return groupAdmin, false
	case terminalPaths[p]:
		return groupTerminal, false
	case p == "/" || p == "/index.html":
		if isTerminalClient(r) {
			return groupTerminal, false
		}
		return groupPage, false
	case isTerminalShorthand(r):
		return groupTerminal, false
	}
	for _, pre := range terminalPrefixes {
		if strings.HasPrefix(p, pre) {
			return groupTerminal, false
		}
	}
	if strings.HasPrefix(p, "/assets/") || strings.Count(p, "/") == 1 && strings.Contains(p, ".") {
		return groupStatic, false
	}
	return groupOther, false
}

// clientAddr is the visitor's address: the TCP peer, or CF-Connecting-IP when
// the peer is the local tunnel connector (never trusted from anyone else).
// visitorKey and the access log share it so both trust headers identically.
func clientAddr(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if peer, err := netip.ParseAddr(ip); err == nil && peer.Unmap().IsLoopback() {
		if cf := r.Header.Get("CF-Connecting-IP"); cf != "" {
			ip = cf
		}
	}
	if addr, err := netip.ParseAddr(ip); err == nil {
		return addr.Unmap().WithZone("").String()
	}
	return ip
}

// visitorCountry is Cloudflare's CF-IPCountry for the request, trusted only
// from the local tunnel connector and only as two letters or digits ("T1"
// is Tor). "XX" (unknown) and anything else give "".
func visitorCountry(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	if peer, err := netip.ParseAddr(ip); err != nil || !peer.Unmap().IsLoopback() {
		return ""
	}
	cc := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry")))
	if len(cc) != 2 || cc == "XX" {
		return ""
	}
	for _, c := range cc {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return cc
}

// EnableTraffic attaches a traffic recorder to the server. Call it before
// Run; the caller runs the returned recorder's Run loop.
func (s *Server) EnableTraffic(st traffic.Store, log *traffic.LogConfig) *traffic.Recorder {
	s.traffic = traffic.New(traffic.Config{
		Store: st, Log: log, Group: trafficGroup, PageGroup: groupPage,
		ClientIP: clientAddr, Country: visitorCountry, IsCLI: isTerminalClient,
		Gauges: s.trafficGauges,
	})
	return s.traffic
}

func (s *Server) trafficGauges() map[string]float64 {
	s.ttyMu.Lock()
	streams := s.ttyTotal
	s.ttyMu.Unlock()
	out := map[string]float64{"streams": float64(streams)}
	if s.hub != nil {
		out["ws"] = float64(s.hub.Count())
	}
	return out
}

// ---- /admin/traffic ----

type trafficRow struct {
	Label                          string
	Requests, OK, Redirect, Client int64
	Limited, Errors                int64
	P50, P95                       string
}

type trafficKV struct {
	Label string
	Value int64
	Pct   string
	W     int // bar width, percent of the largest row
}

type trafficDay struct {
	Day                                       string
	Uniques, Pages, Requests, Limited, Errors int64
}

type trafficBar struct{ X, Y, H int }

type trafficPage struct {
	ViewersNow, StreamsNow                         int
	PeakViewers1h, PeakViewers24h                  int64
	Uniques, Pages, Requests, Limited, Errors      int64
	Req1h, Req24h, LogDrops24h                     int64
	Groups1h, Groups24h                            []trafficRow
	Countries, Referrers, Clients, UniqueCountries []trafficKV
	Days                                           []trafficDay
	Bars                                           []trafficBar
	BarMax                                         int64
	ChartW, ChartH                                 int
	Since, Updated                                 string
}

func (s *Server) adminTraffic(w http.ResponseWriter, r *http.Request) {
	session, _ := s.admin.session(r)
	page := display(r, adminPage{Title: "Traffic", CSRF: session.CSRF})
	tp, err := s.buildTrafficPage(r.Context(), time.Now())
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	page.Traffic = tp
	s.renderAdmin(w, http.StatusOK, page)
}

func percentile(hist []int64, q float64) string {
	var total int64
	for _, n := range hist {
		total += n
	}
	if total == 0 {
		return "–"
	}
	need := max(1, int64(float64(total)*q+0.999999))
	var run int64
	for i, n := range hist {
		run += n
		if run >= need {
			if i < len(traffic.LatencyBuckets) {
				return "≤" + strconv.FormatInt(traffic.LatencyBuckets[i], 10) + " ms"
			}
			return ">" + strconv.FormatInt(traffic.LatencyBuckets[len(traffic.LatencyBuckets)-1], 10) + " ms"
		}
	}
	return "–"
}

// groupRows folds minute rows since cutoff into per-group rows.
func groupRows(rows []store.TrafficRow, cutoff int64) ([]trafficRow, int64) {
	type acc struct {
		row  trafficRow
		hist []int64
	}
	by := map[string]*acc{}
	get := func(g string) *acc {
		a := by[g]
		if a == nil {
			a = &acc{row: trafficRow{Label: g}, hist: make([]int64, len(traffic.LatencyBuckets)+1)}
			by[g] = a
		}
		return a
	}
	var total int64
	for _, row := range rows {
		if b, _ := strconv.ParseInt(row.Bucket, 10, 64); b < cutoff {
			continue
		}
		v := int64(row.Value)
		switch {
		case row.Key == "c:req":
			total += v
		case strings.HasPrefix(row.Key, "c:req:"):
			parts := strings.Split(row.Key[len("c:req:"):], ":")
			if len(parts) != 2 {
				continue
			}
			a := get(parts[0])
			a.row.Requests += v
			switch parts[1] {
			case "1xx", "2xx":
				a.row.OK += v
			case "3xx":
				a.row.Redirect += v
			case "4xx":
				a.row.Client += v
			case "429":
				a.row.Limited += v
			case "5xx":
				a.row.Errors += v
			}
		case strings.HasPrefix(row.Key, "h:"):
			parts := strings.Split(row.Key[2:], ":")
			if len(parts) != 2 {
				continue
			}
			if i, err := strconv.Atoi(parts[1]); err == nil && i >= 0 && i <= len(traffic.LatencyBuckets) {
				get(parts[0]).hist[i] += v
			}
		}
	}
	out := make([]trafficRow, 0, len(by))
	for _, a := range by {
		a.row.P50, a.row.P95 = percentile(a.hist, 0.5), percentile(a.hist, 0.95)
		out = append(out, a.row)
	}
	slices.SortFunc(out, func(a, b trafficRow) int {
		return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Label, b.Label))
	})
	return out, total
}

func topKV(m map[string]int64, n int) []trafficKV {
	var total int64
	out := make([]trafficKV, 0, len(m))
	for k, v := range m {
		total += v
		out = append(out, trafficKV{Label: k, Value: v})
	}
	slices.SortFunc(out, func(a, b trafficKV) int { return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(a.Label, b.Label)) })
	if len(out) > n {
		out = out[:n]
	}
	for i := range out {
		if total > 0 {
			out[i].Pct = fmt.Sprintf("%.1f%%", 100*float64(out[i].Value)/float64(total))
		}
		if top := out[0].Value; top > 0 {
			out[i].W = max(1, int(100*out[i].Value/top))
		}
	}
	return out
}

func (s *Server) buildTrafficPage(ctx context.Context, now time.Time) (*trafficPage, error) {
	now = now.UTC()
	tp := &trafficPage{ChartW: 720, ChartH: 140, Since: now.Add(-24 * time.Hour).Format("02 Jan 15:04 UTC"), Updated: now.Format("15:04 UTC")}
	g := s.trafficGauges()
	tp.ViewersNow, tp.StreamsNow = int(g["ws"]), int(g["streams"])
	if s.st == nil {
		return tp, nil
	}
	mins, err := s.st.ReadTraffic(ctx, store.TrafficMinutes, now.Add(-24*time.Hour).Truncate(time.Minute).Unix())
	if err != nil {
		return nil, err
	}
	hours, err := s.st.ReadTraffic(ctx, store.TrafficHours, now.Add(-24*time.Hour).Truncate(time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	days, err := s.st.ReadTraffic(ctx, store.TrafficDaily, now.AddDate(0, 0, -13).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}

	// Live recorder state that has not been flushed yet is at most a minute
	// old; the page says the figures lag by up to a minute.
	cut1h := now.Add(-time.Hour).Unix()
	tp.Groups1h, tp.Req1h = groupRows(mins, cut1h)
	tp.Groups24h, tp.Req24h = groupRows(mins, 0)

	const barMinutes = 360
	start := now.Truncate(time.Minute).Add(-barMinutes * time.Minute).Unix()
	perMin := make([]int64, barMinutes)
	for _, row := range mins {
		b, _ := strconv.ParseInt(row.Bucket, 10, 64)
		switch row.Key {
		case "c:req":
			if i := (b - start) / 60; i >= 0 && i < barMinutes {
				perMin[i] += int64(row.Value)
			}
		case "g:ws":
			tp.PeakViewers24h = max(tp.PeakViewers24h, int64(row.Value))
			if b >= cut1h {
				tp.PeakViewers1h = max(tp.PeakViewers1h, int64(row.Value))
			}
		case "c:logdrop":
			tp.LogDrops24h += int64(row.Value)
		}
	}
	for _, v := range perMin {
		tp.BarMax = max(tp.BarMax, v)
	}
	barW := tp.ChartW / barMinutes
	for i, v := range perMin {
		h := 0
		if tp.BarMax > 0 {
			h = int(float64(v) / float64(tp.BarMax) * float64(tp.ChartH))
		}
		tp.Bars = append(tp.Bars, trafficBar{X: i * barW, Y: tp.ChartH - h, H: h})
	}

	countries, refs, clients := map[string]int64{}, map[string]int64{}, map[string]int64{}
	for _, row := range hours {
		v := int64(row.Value)
		switch {
		case strings.HasPrefix(row.Key, "c:page_cc:"):
			countries[row.Key[len("c:page_cc:"):]] += v
		case strings.HasPrefix(row.Key, "c:ref:"):
			refs[row.Key[len("c:ref:"):]] += v
		case strings.HasPrefix(row.Key, "c:client:"):
			clients[row.Key[len("c:client:"):]] += v
		}
	}
	tp.Countries, tp.Referrers, tp.Clients = topKV(countries, 15), topKV(refs, 15), topKV(clients, 5)

	today := now.Format(time.DateOnly)
	byDay := map[string]*trafficDay{}
	uniqueCC := map[string]int64{}
	for _, row := range days {
		d := byDay[row.Bucket]
		if d == nil {
			d = &trafficDay{Day: row.Bucket}
			byDay[row.Bucket] = d
		}
		v := int64(row.Value)
		switch {
		case row.Key == "u:all":
			d.Uniques = v
		case row.Key == "c:page":
			d.Pages = v
		case row.Key == "c:req":
			d.Requests = v
		case row.Key == "c:429":
			d.Limited = v
		case row.Key == "c:5xx":
			d.Errors = v
		case strings.HasPrefix(row.Key, "u:cc:") && row.Bucket == today:
			uniqueCC[row.Key[len("u:cc:"):]] = v
		}
	}
	tp.UniqueCountries = topKV(uniqueCC, 15)
	for _, d := range byDay {
		tp.Days = append(tp.Days, *d)
	}
	slices.SortFunc(tp.Days, func(a, b trafficDay) int { return cmp.Compare(b.Day, a.Day) })
	if d := byDay[today]; d != nil {
		tp.Uniques, tp.Pages, tp.Requests, tp.Limited, tp.Errors = d.Uniques, d.Pages, d.Requests, d.Limited, d.Errors
	}
	return tp, nil
}
