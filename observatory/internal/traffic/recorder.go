// Package traffic records how the site is used, for the operator only.
//
// It keeps three things:
//
//   - per-minute and per-hour aggregate counters (requests by route group and
//     status class, a latency histogram, client mix, visitor countries and
//     referrer hosts), stored in SQLite with no address, user agent, path or
//     query;
//   - a daily unique-visitor estimate: browser page loads are hashed with a
//     random in-memory seed that is replaced every UTC day (and on restart)
//     into a HyperLogLog sketch, so only a count survives;
//   - a 7-day access log (see Entry), the only place visitor addresses are
//     written, kept on local disk and never served over HTTP.
package traffic

import (
	"bufio"
	"context"
	"errors"
	"hash/maphash"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

// Store is the subset of *store.Store the recorder needs.
type Store interface {
	WriteTraffic(ctx context.Context, table store.TrafficTable, bucket any, vals map[string]float64) error
	ReadTraffic(ctx context.Context, table store.TrafficTable, since any) ([]store.TrafficRow, error)
	PruneTraffic(ctx context.Context, now time.Time) error
}

// Config wires the recorder to the HTTP server's own view of a request.
type Config struct {
	Store Store // nil keeps aggregates in memory only (tests)
	Log   *LogConfig
	// Group names the route group (a small fixed set) and whether the
	// request is long-lived (WebSocket, streams): those are counted when
	// their headers go out and kept out of the latency histogram.
	Group func(r *http.Request) (group string, longLived bool)
	// PageGroup is the group whose browser loads count as page views and
	// unique visitors.
	PageGroup string
	ClientIP  func(r *http.Request) string // full address; trusted headers only
	Country   func(r *http.Request) string // "" or a two-character code
	IsCLI     func(r *http.Request) bool
	// Gauges is sampled every few seconds; each minute keeps the maximum.
	Gauges func() map[string]float64
	Now    func() time.Time
}

// Latency histogram upper bounds in milliseconds; the last bucket is +Inf.
var LatencyBuckets = []int64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000}

const (
	maxRefHostsPerHour = 100
	maxCountrySketches = 300
	uniqueSketchP      = 14 // 16 KiB, about 0.8% error
	countrySketchP     = 10 // 1 KiB, about 3% error
	gaugeEvery         = 10 * time.Second
	flushEvery         = time.Minute
	maxUALen           = 256
)

// Recorder implements the middleware and the flush loop.
type Recorder struct {
	cfg Config
	log *accessLog

	mu      sync.Mutex
	minutes map[int64]map[string]float64
	hours   map[int64]map[string]float64
	days    map[string]map[string]float64 // c: counters and final u: values

	day     string
	seed    maphash.Seed
	uAll    *hll
	uCC     map[string]*hll
	uBase   map[string]float64 // today's uniques written before this process started
	refHour int64
	refSeen map[string]struct{}
}

// New returns a recorder. Call Run to flush; Middleware works without it.
func New(cfg Config) *Recorder {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	r := &Recorder{cfg: cfg, minutes: map[int64]map[string]float64{}, hours: map[int64]map[string]float64{},
		days: map[string]map[string]float64{}, uBase: map[string]float64{}}
	if cfg.Log != nil && cfg.Log.Dir != "" {
		r.log = newAccessLog(*cfg.Log)
	}
	r.rotate(cfg.Now().UTC().Format(time.DateOnly))
	return r
}

// rotate starts a new unique-visitor day with a fresh seed. Callers hold mu
// (or own r exclusively).
func (r *Recorder) rotate(day string) {
	if r.day != "" && r.uAll != nil {
		// Keep the closing estimate of the day that just ended.
		r.bump(r.days, r.day, r.uniqueVals())
	}
	r.day = day
	r.seed = maphash.MakeSeed()
	r.uAll = newHLL(uniqueSketchP)
	r.uCC = map[string]*hll{}
	r.uBase = map[string]float64{}
}

func (r *Recorder) uniqueVals() map[string]float64 {
	out := map[string]float64{"u:all": r.uBase["u:all"] + round(r.uAll.estimate())}
	for cc, h := range r.uCC {
		k := "u:cc:" + cc
		out[k] = r.uBase[k] + round(h.estimate())
	}
	for k, v := range r.uBase { // countries seen only before a restart
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	return out
}

func round(f float64) float64 { return float64(int64(f + 0.5)) }

// bump merges vals into bucket b of m, replacing u: and g: keys by rule.
func (r *Recorder) bump(m any, b any, vals map[string]float64) {
	var target map[string]float64
	switch mm := m.(type) {
	case map[int64]map[string]float64:
		k := b.(int64)
		if mm[k] == nil {
			mm[k] = map[string]float64{}
		}
		target = mm[k]
	case map[string]map[string]float64:
		k := b.(string)
		if mm[k] == nil {
			mm[k] = map[string]float64{}
		}
		target = mm[k]
	}
	for k, v := range vals {
		switch k[:2] {
		case "u:":
			target[k] = v
		case "g:":
			target[k] = max(target[k], v)
		default:
			target[k] += v
		}
	}
}

// statusClass buckets a status code; 429 is kept apart from other 4xx.
func statusClass(code int) string {
	switch {
	case code == http.StatusTooManyRequests:
		return "429"
	case code < 200:
		return "1xx"
	case code < 300:
		return "2xx"
	case code < 400:
		return "3xx"
	case code < 500:
		return "4xx"
	}
	return "5xx"
}

var botNeedles = []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "embedly", "headless",
	"python-", "go-http-client", "okhttp", "java/", "scrapy", "monitor", "uptime", "feed", "rss"}

func (r *Recorder) clientClass(req *http.Request) string {
	if r.cfg.IsCLI != nil && r.cfg.IsCLI(req) {
		return "cli"
	}
	ua := strings.ToLower(req.Header.Get("User-Agent"))
	if ua == "" {
		return "bot"
	}
	for _, n := range botNeedles {
		if strings.Contains(ua, n) {
			return "bot"
		}
	}
	return "browser"
}

// refHost reduces a Referer to a bounded, safe host label, or "".
func refHost(req *http.Request) string {
	raw := req.Header.Get("Referer")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host == "" || strings.EqualFold(host, strings.TrimPrefix(hostOnly(req.Host), "www.")) {
		return "" // our own pages
	}
	if len(host) > 64 {
		return "other"
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return "other"
		}
	}
	return host
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.ToLower(host)
	}
	return strings.ToLower(h)
}

func clipUA(s string) string {
	if len(s) <= maxUALen {
		return s
	}
	s = s[:maxUALen]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func latencyBucket(ms int64) string {
	for i, b := range LatencyBuckets {
		if ms <= b {
			return strconv.Itoa(i)
		}
	}
	return strconv.Itoa(len(LatencyBuckets))
}

// observe folds one finished (or upgraded) request into the aggregates and
// queues its access-log line.
func (r *Recorder) observe(req *http.Request, group string, long bool, status int, bytes int64, dur time.Duration, start time.Time) {
	cls := statusClass(status)
	client := r.clientClass(req)
	cc := ""
	if r.cfg.Country != nil {
		cc = r.cfg.Country(req)
	}
	ip := ""
	if r.cfg.ClientIP != nil {
		ip = r.cfg.ClientIP(req)
	}
	ua := req.Header.Get("User-Agent")
	page := group == r.cfg.PageGroup && client == "browser" && status < 400
	ref := ""
	if page {
		ref = refHost(req)
	}
	ms := dur.Milliseconds()
	utc := start.UTC()
	minute := utc.Truncate(time.Minute).Unix()
	hour := utc.Truncate(time.Hour).Unix()
	day := utc.Format(time.DateOnly)

	mins := map[string]float64{"c:req": 1, "c:req:" + group + ":" + cls: 1, "c:bytes": float64(bytes)}
	if !long {
		mins["h:"+group+":"+latencyBucket(ms)] = 1
	}
	hrs := map[string]float64{"c:client:" + client: 1}
	dly := map[string]float64{"c:req": 1}
	switch cls {
	case "429":
		dly["c:429"] = 1
	case "5xx":
		dly["c:5xx"] = 1
	}
	if page {
		mins["c:page"] = 1
		dly["c:page"] = 1
		label := cc
		if label == "" {
			label = "??"
		}
		hrs["c:page_cc:"+label] = 1
	}

	r.mu.Lock()
	if day > r.day {
		r.rotate(day)
	}
	if page {
		if ref != "" {
			if hour != r.refHour {
				r.refHour, r.refSeen = hour, map[string]struct{}{}
			}
			if _, ok := r.refSeen[ref]; !ok && len(r.refSeen) >= maxRefHostsPerHour {
				ref = "other"
			} else {
				r.refSeen[ref] = struct{}{}
			}
			hrs["c:ref:"+ref] = 1
		}
		if day == r.day {
			h := maphash.String(r.seed, ip+"\x00"+ua)
			r.uAll.add(h)
			if cc != "" {
				s := r.uCC[cc]
				if s == nil && len(r.uCC) < maxCountrySketches {
					s = newHLL(countrySketchP)
					r.uCC[cc] = s
				}
				if s != nil {
					s.add(h)
				}
			}
		}
	}
	r.bump(r.minutes, minute, mins)
	r.bump(r.hours, hour, hrs)
	r.bump(r.days, day, dly)
	r.mu.Unlock()

	if r.log != nil {
		route := req.Pattern
		if route == "" {
			route = "-" // refused before routing (rate limit, startup gate)
		}
		r.log.enqueue(Entry{Time: utc.Format(time.RFC3339), IP: ip, Method: req.Method, Route: route, Group: group,
			Status: status, Bytes: bytes, Ms: ms, UA: clipUA(ua), Referer: ref, Country: cc})
	}
}

// Middleware records every request that reaches it. Install it inside the
// server's handler so the mux's matched pattern is visible afterwards.
func (r *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := r.cfg.Now()
		group, long := "other", false
		if r.cfg.Group != nil {
			group, long = r.cfg.Group(req)
		}
		ww := &respWriter{ResponseWriter: w}
		done := false
		finish := func(status int) {
			if done {
				return
			}
			done = true
			r.observe(req, group, long, status, ww.bytes, r.cfg.Now().Sub(start), start)
		}
		if long {
			ww.onHeader = finish
		}
		next.ServeHTTP(ww, req)
		status := ww.status
		if !ww.wrote {
			status = http.StatusOK
		}
		finish(status)
	})
}

// respWriter captures the status and size, and passes Flush, Hijack and
// Unwrap through so streams and WebSocket upgrades keep working.
type respWriter struct {
	http.ResponseWriter
	status   int
	bytes    int64
	wrote    bool
	onHeader func(int)
}

func (w *respWriter) header(code int) {
	if w.wrote {
		return
	}
	w.wrote, w.status = true, code
	if w.onHeader != nil {
		w.onHeader(code)
	}
}

func (w *respWriter) WriteHeader(code int) {
	if code >= 200 || code == http.StatusSwitchingProtocols {
		w.header(code)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *respWriter) Write(b []byte) (int, error) {
	w.header(http.StatusOK)
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *respWriter) Flush() {
	w.header(http.StatusOK)
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *respWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.header(http.StatusSwitchingProtocols)
	}
	return conn, rw, err
}

func (w *respWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Run samples gauges and flushes aggregates until ctx ends, then writes the
// last partial minute and drains the access log.
func (r *Recorder) Run(ctx context.Context) error {
	if r.cfg.Store != nil {
		r.loadBase(ctx)
	}
	logDone := make(chan struct{})
	logStopped := make(chan struct{})
	if r.log != nil {
		go func() { defer close(logStopped); r.log.run(logDone) }()
	} else {
		close(logStopped)
	}
	gauge := time.NewTicker(gaugeEvery)
	defer gauge.Stop()
	flush := time.NewTicker(flushEvery)
	defer flush.Stop()
	lastPrune := time.Time{}
	for {
		select {
		case <-ctx.Done():
			r.sampleGauges()
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			r.Flush(fctx)
			cancel()
			close(logDone)
			<-logStopped
			return nil
		case <-gauge.C:
			r.sampleGauges()
		case now := <-flush.C:
			r.Flush(ctx)
			if r.cfg.Store != nil && now.Sub(lastPrune) >= time.Hour {
				if err := r.cfg.Store.PruneTraffic(ctx, now); err != nil && ctx.Err() == nil {
					slog.Warn("traffic prune failed", "err", err)
				}
				lastPrune = now
			}
		}
	}
}

// loadBase picks up today's unique counts written before a restart. The new
// seed cannot recognise earlier visitors, so a restart can count a visitor
// twice that day; it never undercounts.
func (r *Recorder) loadBase(ctx context.Context) {
	r.mu.Lock()
	day := r.day
	r.mu.Unlock()
	rows, err := r.cfg.Store.ReadTraffic(ctx, store.TrafficDaily, day)
	if err != nil {
		slog.Warn("traffic load failed", "err", err)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.day != day {
		return
	}
	for _, row := range rows {
		if row.Bucket == day && strings.HasPrefix(row.Key, "u:") {
			r.uBase[row.Key] = row.Value
		}
	}
}

func (r *Recorder) sampleGauges() {
	if r.cfg.Gauges == nil {
		return
	}
	vals := map[string]float64{}
	for k, v := range r.cfg.Gauges() {
		vals["g:"+k] = v
	}
	minute := r.cfg.Now().UTC().Truncate(time.Minute).Unix()
	r.mu.Lock()
	r.bump(r.minutes, minute, vals)
	r.mu.Unlock()
}

// Flush writes everything gathered so far. Every key merges (adds, maxes or
// replaces) in the store, so flushing a partial minute is safe.
func (r *Recorder) Flush(ctx context.Context) {
	r.mu.Lock()
	now := r.cfg.Now().UTC()
	if day := now.Format(time.DateOnly); day > r.day {
		r.rotate(day)
	}
	r.bump(r.days, r.day, r.uniqueVals())
	mins, hrs, days := r.minutes, r.hours, r.days
	r.minutes, r.hours, r.days = map[int64]map[string]float64{}, map[int64]map[string]float64{}, map[string]map[string]float64{}
	r.mu.Unlock()
	if r.log != nil {
		if n := r.log.takeDropped(); n > 0 {
			m := now.Truncate(time.Minute).Unix()
			if mins[m] == nil {
				mins[m] = map[string]float64{}
			}
			mins[m]["c:logdrop"] += float64(n)
		}
	}
	if r.cfg.Store == nil {
		return
	}
	var errs []error
	for b, v := range mins {
		errs = append(errs, r.cfg.Store.WriteTraffic(ctx, store.TrafficMinutes, b, v))
	}
	for b, v := range hrs {
		errs = append(errs, r.cfg.Store.WriteTraffic(ctx, store.TrafficHours, b, v))
	}
	for b, v := range days {
		errs = append(errs, r.cfg.Store.WriteTraffic(ctx, store.TrafficDaily, b, v))
	}
	if err := errors.Join(errs...); err != nil && ctx.Err() == nil {
		slog.Warn("traffic flush failed", "err", err)
	}
}
