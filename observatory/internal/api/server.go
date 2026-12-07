// Package api serves the public HTTP API, the live WebSocket stream and the
// embedded UI. Nothing it returns contains an IP address.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/golang-lru/v2/simplelru"
	"golang.org/x/time/rate"

	"github.com/amanverasia/dht-tracker/observatory/internal/agg"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/traffic"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// LiveSource supplies the cached full state frame, sent to each new
// WebSocket viewer, and its lite variant (no graph), which /api/live serves
// to polling viewers.
type LiveSource interface {
	LiveJSON() []byte
	LiveLiteJSON() []byte
}

type Config struct {
	Addr            string // e.g. 127.0.0.1:8090
	SearchPerMinute int
	// APIPerMinute is the looser per-visitor limit on every /api/* request
	// that reaches the origin (cache misses), with a burst of a third of it.
	APIPerMinute int
	// Health reports why the process is unhealthy, or nil. /healthz answers
	// 503 with that reason, so deploy checks notice a stalled component.
	// A nil Health is always healthy.
	Health func(now time.Time) error
	// Ready reports whether the store may be read. Until it does, /api/*
	// and /ws answer 503, so rows stored under older safety rules are never
	// served before the startup sweep re-checks them; /healthz and the UI
	// answer at once. A nil Ready is always ready.
	Ready func() bool
	// SweptAt is when the startup safety sweep finished, or the zero time
	// while it is still running. /healthz reports its age. Optional.
	SweptAt func() time.Time
	// AdminAccess names the Cloudflare Access application that guards
	// /admin. Nil (or invalid) disables every admin route; there is no
	// password fallback.
	AdminAccess *AccessConfig
	Denylist    *denylist.List
	// PublicURL is the site's origin (no trailing slash), used for the links
	// inside feeds. A cached feed must not take it from the request's Host.
	// Default https://dht-tracker.esdy.cc.
	PublicURL string
	// Lookups returns up to n of the latest finished lookups, anonymised to
	// ring slices, newest first. Optional.
	Lookups func(n int) []wire.LookupTrace
	// Node describes this node for the About-this-node page. Optional.
	Node *NodeInfo
}

type Server struct {
	cfg     Config
	st      *store.Store
	live    LiveSource
	hub     *Hub
	static  fs.FS
	limiter *visitors
	api     *visitors
	// wsConnects limits how often one visitor may open a WebSocket: each
	// new socket costs a full state frame.
	wsConnects *visitors
	reports    *visitors
	// clientErrors limits browser error reports per visitor (clienterror.go).
	clientErrors *visitors
	clientBudget *rate.Limiter
	// reportBudget caps title reports across all visitors, as clientBudget
	// does for browser error reports.
	reportBudget *rate.Limiter
	// searchSem bounds concurrent full-text searches: each can scan a lot of
	// the index, and all share the store's few connections.
	searchSem     chan struct{}
	searchTimeout time.Duration
	admin         *adminAuth
	adminMu       sync.Mutex
	reportDedup   *reportDeduper
	traffic       *traffic.Recorder
	adminFonts    adminFonts
	ttyMu         sync.Mutex
	ttyStreams    map[string]int
	ttyTotal      int
	ksMu          sync.Mutex
	ksRaw         []byte
	ksVal         wire.Keyspace
	shutdown      chan struct{}
	shutdownOnce  sync.Once
	// agg holds slow aggregates (full-table group-bys) and short the cheap
	// ones, each built at most once per TTL however many visitors ask.
	agg      *ttlCache
	short    *ttlCache
	og       *ttlCache
	series   *ttlCache
	hot      *ttlCache
	termFast *ttlCache
	term     *ttlCache
}

const (
	// maxSearches is how many searches may run at once.
	maxSearches = 4
	// searchTimeout bounds a search, including the wait for a free slot.
	searchTimeout = 3 * time.Second
)

// reportsPerMinute bounds title reports per visitor (burst a third of it).
const reportsPerMinute = 6

// reportReasons are the reasons a visitor can give; only these fixed codes
// are stored, never free text.
var reportReasons = map[string]bool{"abuse": true, "adult": true, "other": true}

// wsConnectsPerMinute bounds WebSocket upgrades per visitor (burst a third
// of it), enough for a few tabs and the client's reconnect backoff.
// The initial burst (a third of this) fits all per-visitor sockets plus
// reconnects, so opening several tabs does not exhaust it immediately.
const wsConnectsPerMinute = 60

func New(cfg Config, st *store.Store, live LiveSource, hub *Hub, static fs.FS) *Server {
	if cfg.SearchPerMinute <= 0 {
		cfg.SearchPerMinute = 30
	}
	if cfg.APIPerMinute <= 0 {
		cfg.APIPerMinute = 120
	}
	if cfg.PublicURL == "" {
		cfg.PublicURL = "https://dht-tracker.esdy.cc"
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	var admin *adminAuth
	if cfg.AdminAccess != nil {
		if v, err := newAccessVerifier(*cfg.AdminAccess); err == nil {
			admin = newAdminAuth(v)
		}
	}
	return &Server{cfg: cfg, st: st,
		agg:      newTTLCache(insightsTTL),
		short:    newTTLCache(boardsTTL),
		og:       newTTLCache(ogTTL),
		series:   newBoundedTTLCache(30*time.Second, 256),
		hot:      newBoundedTTLCache(10*time.Second, 512),
		termFast: newBoundedTTLCache(2*time.Second, 64),
		term:     newBoundedTTLCache(15*time.Second, 512),
		live:     live, hub: hub, static: static,
		limiter: newVisitors(cfg.SearchPerMinute), api: newVisitors(cfg.APIPerMinute), wsConnects: newVisitors(wsConnectsPerMinute),
		reports: newVisitors(reportsPerMinute), clientErrors: newVisitors(clientErrorsPerMinute), clientBudget: newClientErrorBudget(),
		reportBudget: rate.NewLimiter(rate.Every(10*time.Second), 15), reportDedup: newReportDeduper(),
		searchSem: make(chan struct{}, maxSearches), searchTimeout: searchTimeout,
		admin: admin, shutdown: make(chan struct{}), adminFonts: findAdminFonts(static)}
}

func (s *Server) closeShutdown() {
	s.shutdownOnce.Do(func() {
		if s.shutdown != nil {
			close(s.shutdown)
		}
	})
}

// InvalidateCaches clears cached public aggregates and listings immediately
// after a moderation override or denylist reload.
func (s *Server) InvalidateCaches() {
	if s == nil {
		return
	}
	s.short.invalidate()
	s.agg.invalidate()
	s.hot.invalidate()
	s.term.invalidate()
	s.termFast.invalidate()
	s.og.invalidate()
}

var ranges = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "48h": 48 * time.Hour}

var categories = map[string]bool{"": true, "video": true, "audio": true, "software": true, "games": true,
	"books": true, "images": true, "archives": true, "adult": true, "other": true}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Each route accepts only its own query parameters, so junk parameters
	// cannot mint fresh edge-cache keys.
	mux.HandleFunc("GET /api/live", only(s.handleLive, "lite"))
	mux.HandleFunc("GET /api/series", only(s.handleSeries, "metric", "range"))
	mux.HandleFunc("GET /api/distributions", only(s.handleDistributions, "at"))
	mux.HandleFunc("GET /api/torrents/recent", only(s.handleRecent, "limit", "category"))
	mux.HandleFunc("GET /api/torrents/top", only(s.handleTop, "limit"))
	mux.HandleFunc("GET /api/series/batch", only(s.handleSeriesBatch, "metric", "range"))
	mux.HandleFunc("GET /api/torrent/{infohash}", only(s.handleTorrent))
	mux.HandleFunc("GET /api/snapshots", only(s.handleSnapshots))
	mux.HandleFunc("GET /api/history", only(s.handleHistory))
	mux.HandleFunc("GET /api/asns", only(s.handleASNs))
	mux.HandleFunc("GET /api/countries", only(s.handleCountries))
	mux.HandleFunc("GET /api/ecosystem", only(s.handleEcosystem))
	mux.HandleFunc("GET /api/referrals", only(s.handleReferrals))
	mux.HandleFunc("GET /api/archive", only(s.handleArchive, "days"))
	mux.HandleFunc("GET /api/keyspace", only(s.handleKeyspace))
	mux.HandleFunc("GET /api/lookups", only(s.handleLookups))
	mux.HandleFunc("GET /api/insights", only(s.handleInsights))
	mux.HandleFunc("GET /api/leaderboards", only(s.handleLeaderboards, "window"))
	mux.HandleFunc("GET /api/node", only(s.handleNode))
	mux.HandleFunc("GET /api/wire", only(s.handleAPIWire, "method", "limit"))
	mux.HandleFunc("GET /badge.svg", only(s.handleBadge, "metric", "label"))
	mux.HandleFunc("GET /og.png", only(s.handleOGPNG))
	mux.HandleFunc("GET /og.svg", only(s.handleOGSVG))
	mux.HandleFunc("GET /txt", only(s.handleTerminalHome, "plain", "width"))
	mux.HandleFunc("GET /help", only(s.handleTerminalHelp, "plain"))
	mux.HandleFunc("GET /oneline", only(s.handleTerminalOneline, "plain", "format"))
	mux.HandleFunc("GET /metrics.txt", only(s.handleMetricsTxt))
	mux.HandleFunc("GET /ring", only(s.handleTerminalRing, "plain"))
	mux.HandleFunc("GET /map", only(s.handleTerminalMap, "plain", "width"))
	mux.HandleFunc("GET /country/{code}", only(s.handleTerminalCountry, "plain"))
	mux.HandleFunc("GET /as/{asn}", only(s.handleTerminalAS, "plain"))
	mux.HandleFunc("GET /compare/{a}/{b}", only(s.handleTerminalCompare, "plain"))
	mux.HandleFunc("GET /hash/{text...}", only(s.handleTerminalHash, "plain"))
	mux.HandleFunc("GET /key/{hex}", only(s.handleTerminalKey, "plain"))
	mux.HandleFunc("GET /top", only(s.handleTerminalTop, "limit", "plain", "width"))
	mux.HandleFunc("GET /recent", only(s.handleTerminalRecent, "cat", "limit", "plain", "width"))
	mux.HandleFunc("GET /search/{query...}", only(s.handleTerminalSearch, "cat", "limit", "plain", "width"))
	mux.HandleFunc("GET /live", only(s.handleTerminalLive, "plain", "once"))
	mux.HandleFunc("GET /seismo", only(s.handleTerminalSeismo, "plain", "once"))
	mux.HandleFunc("GET /wire", only(s.handleTerminalWire, "method", "plain", "once"))
	mux.HandleFunc("GET /feeds/recent.xml", only(s.handleFeedRSS, "category", "q", "limit"))
	mux.HandleFunc("GET /feeds/recent.json", only(s.handleFeedJSON, "category", "q", "limit"))
	mux.HandleFunc("GET /api/search", only(s.handleSearch, "q", "limit", "category", "ext", "min_size", "max_size", "scraped"))
	mux.HandleFunc("POST /api/report", only(s.handleReport, "infohash", "reason"))
	mux.HandleFunc("POST /api/client-error", only(s.handleClientError))
	mux.HandleFunc("GET /healthz", only(s.handleHealthz, "ready"))
	mux.HandleFunc("GET /.well-known/security.txt", only(handleSecurityTxt))
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.Handle("/admin/", s.adminHandler())
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/admin/", http.StatusSeeOther)
	})
	mux.Handle("/", s.staticHandler())
	h := securityHeaders(s.gate(s.limitAPI(mux)))
	if s.traffic != nil {
		// Outermost, so refused (429/503) requests are counted too; the mux
		// sets the matched pattern on the same request it sees.
		h = s.traffic.Middleware(h)
	}
	return h
}

// healthz is the /healthz body.
type healthz struct {
	OK    bool `json:"ok"`
	Ready bool `json:"ready"` // the startup safety sweep has finished
	// SweepAgeSeconds is how long ago the sweep finished; absent while it runs.
	SweepAgeSeconds *int64 `json:"sweepAgeSeconds,omitempty"`
	Error           string `json:"error,omitempty"`
}

// handleHealthz answers 200 while the process is healthy, even during the
// startup sweep (so systemd and plain liveness checks are satisfied), and
// 503 when a component has stalled. The body says whether the process is
// ready to serve store data. /healthz?ready=1 also answers 503 until it is,
// for deploy checks that must wait for the sweep.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	h := healthz{OK: true, Ready: s.cfg.Ready == nil || s.cfg.Ready()}
	if s.cfg.SweptAt != nil {
		if at := s.cfg.SweptAt(); !at.IsZero() {
			age := max(0, int64(now.Sub(at).Seconds()))
			h.SweepAgeSeconds = &age
		}
	}
	status := http.StatusOK
	if s.cfg.Health != nil {
		if err := s.cfg.Health(now); err != nil {
			h.OK, h.Error, status = false, err.Error(), http.StatusServiceUnavailable
		}
	}
	if status == http.StatusOK && !h.Ready && r.URL.Query().Get("ready") == "1" {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(h)
}

// only rejects a request carrying any query parameter not in allowed.
func only(h http.HandlerFunc, allowed ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for k := range r.URL.Query() {
			if !slices.Contains(allowed, k) {
				bad(w, "unknown parameter "+strconv.Quote(k))
				return
			}
		}
		h(w, r)
	}
}

// limited reports whether path is one of the routes that read the store and
// so share the per-visitor limit and the startup gate: the API, feeds, and terminal views.
func limited(path string) bool {
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/feeds/") {
		return true
	}
	switch path {
	case "/badge.svg", "/og.png", "/og.svg", "/txt", "/oneline", "/metrics.txt",
		"/ring", "/map", "/top", "/recent", "/live", "/seismo", "/wire":
		return true
	}
	return strings.HasPrefix(path, "/country/") ||
		strings.HasPrefix(path, "/as/") ||
		strings.HasPrefix(path, "/compare/") ||
		strings.HasPrefix(path, "/hash/") ||
		strings.HasPrefix(path, "/key/") ||
		strings.HasPrefix(path, "/search/")
}

func isTerminalShorthand(r *http.Request) bool {
	if !isTerminalClient(r) {
		return false
	}
	if r.URL.Path == "/" {
		return true
	}
	trimmed := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	return isTwoLetterCode(trimmed) || isASNShorthand(trimmed)
}

// limitAPI holds each visitor to Config.APIPerMinute requests to store-backed
// API, feed, and terminal endpoints (including CLI shorthands).
func (s *Server) limitAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (limited(r.URL.Path) || r.URL.Path == "/help" || isTerminalShorthand(r)) && !s.api.allow(visitorKey(r), time.Now()) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "10")
			http.Error(w, "too many requests; slow down", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy is defense in depth for a site that shows titles and
// paths chosen by strangers: the DOM is built from text nodes, and even if
// that ever slipped, no script but the site's own files could run. Styles
// allow 'unsafe-inline' because the UI and Plot set style attributes. Fonts
// are self-hosted. The one third party is Cloudflare Web Analytics, which the
// edge injects: its beacon script (loaded with an integrity hash) and the
// endpoint it reports page views to. No inline script is allowed.
const (
	analyticsScriptOrigin  = "https://static.cloudflareinsights.com"
	analyticsConnectOrigin = "https://cloudflareinsights.com"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self' " + analyticsScriptOrigin + "; " +
	"style-src 'self' 'unsafe-inline'; font-src 'self'; " +
	"img-src 'self' data:; connect-src 'self' " + analyticsConnectOrigin + "; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'"

// embedContentSecurityPolicy is the policy for /embed alone, the widget page
// made to sit in other sites' iframes. It differs only in frame-ancestors.
var embedContentSecurityPolicy = strings.Replace(contentSecurityPolicy, "frame-ancestors 'none'", "frame-ancestors *", 1)

// embedPath is the one route that may be framed by other sites.
const embedPath = "/embed"

// securityHeaders sets the security headers on every response. Every route
// refuses framing except /embed, which is built to be embedded.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if r.URL.Path == embedPath {
			h.Set("Content-Security-Policy", embedContentSecurityPolicy)
		} else {
			h.Set("Content-Security-Policy", contentSecurityPolicy)
			h.Set("X-Frame-Options", "DENY")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		next.ServeHTTP(w, r)
	})
}

// gate answers 503 for data endpoints until Config.Ready reports true.
func (s *Server) gate(next http.Handler) http.Handler {
	if s.cfg.Ready == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Ready() && (limited(r.URL.Path) || r.URL.Path == "/ws" || isTerminalShorthand(r)) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "5")
			http.Error(w, "starting up; try again shortly", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// httpServer is the listening server. The timeouts bound slow clients; they
// do not affect /ws: net/http clears a connection's deadlines when the
// handler hijacks it (as websocket.Accept does), and the hub then sets its
// own per-write deadlines. Nothing else streams.
func (s *Server) httpServer() *http.Server {
	return &http.Server{Addr: s.cfg.Addr, Handler: s.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
}

// Run serves until ctx is done. It returns only once in-flight requests
// have finished (or the 5 s shutdown timeout passed), so the store can be
// closed safely after it returns.
func (s *Server) Run(ctx context.Context) error {
	srv := s.httpServer()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		s.closeShutdown()
		s.hub.CloseAll()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	go s.limiter.sweepLoop(ctx)
	go s.api.sweepLoop(ctx)
	go s.wsConnects.sweepLoop(ctx)
	go s.clientErrors.sweepLoop(ctx)
	go s.reports.sweepLoop(ctx)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	key := visitorKey(r)
	if !s.wsConnects.allow(key, time.Now()) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "10")
		http.Error(w, "reconnecting too fast; slow down", http.StatusTooManyRequests)
		return
	}
	s.hub.serve(w, r, key, s.live.LiveJSON())
}

func writeJSON(w http.ResponseWriter, cache string, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cache)
	json.NewEncoder(w).Encode(v)
}

func bad(w http.ResponseWriter, msg string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, msg, http.StatusBadRequest)
}

// busy answers a search that waited or ran past searchTimeout.
func busy(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "5")
	http.Error(w, "search is busy; try again shortly", http.StatusServiceUnavailable)
}

func serverError(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// handleLive serves the polling fallback. It always sends the lite frame:
// the full one, with the graph, goes only to WebSocket viewers.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=2")
	w.Write(s.live.LiveLiteJSON())
}

var (
	errNotFound      = errors.New("not found")
	errEmptySnapshot = errors.New("empty snapshot")
)

type redirectSnapshotErr struct{ ts time.Time }

func (e *redirectSnapshotErr) Error() string { return "redirect snapshot" }

func (s *Server) latestSnapshotRaw(ctx context.Context) ([]byte, error) {
	b, err := s.series.getBytes(ctx, "dist:latest", func(bctx context.Context) ([]byte, error) {
		if s.st == nil {
			return nil, errEmptySnapshot
		}
		_, data, err := s.st.Snapshot(bctx, time.Now())
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errEmptySnapshot
		}
		return data, nil
	})
	if errors.Is(err, errEmptySnapshot) {
		return []byte(`{}`), nil
	}
	return b, err
}

func (s *Server) cachedSeriesJSON(ctx context.Context, metric, rg string, d time.Duration) ([]byte, error) {
	return s.series.get(ctx, "series:"+metric+":"+rg, func(bctx context.Context) (any, error) {
		pts, err := s.st.Series(bctx, metric, time.Now().Add(-d))
		if err != nil {
			return nil, err
		}
		out := wire.Series{Metric: metric, Points: make([]wire.Point, len(pts))}
		for i, p := range pts {
			out.Points[i] = wire.Point{T: p.Minute.Unix(), V: p.Value}
		}
		return out, nil
	})
}

func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	metric := q.Get("metric")
	if !agg.KnownMetric(metric) {
		bad(w, "unknown metric")
		return
	}
	rg := q.Get("range")
	if rg == "" {
		rg = "48h"
	}
	d, ok := ranges[rg]
	if !ok {
		bad(w, "range must be 1h, 6h, 24h or 48h")
		return
	}
	body, err := s.cachedSeriesJSON(r.Context(), metric, rg, d)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(body)
}

// clampAt bounds a requested snapshot time to the data kept: the last 48 h.
func clampAt(n int64, now time.Time) time.Time {
	lo, hi := now.Add(-48*time.Hour).Unix(), now.Unix()
	return time.Unix(min(max(n, lo), hi), 0)
}

func (s *Server) handleDistributions(w http.ResponseWriter, r *http.Request) {
	at, asked := time.Now(), false
	if v := r.URL.Query().Get("at"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			bad(w, "at must be a unix timestamp")
			return
		}
		at, asked = clampAt(n, at), true
	}
	var (
		data []byte
		err  error
	)
	if !asked {
		data, err = s.latestSnapshotRaw(r.Context())
	} else {
		key := "dist:" + strconv.FormatInt(at.Unix(), 10)
		data, err = s.series.getBytes(r.Context(), key, func(bctx context.Context) ([]byte, error) {
			ts, raw, err := s.st.Snapshot(bctx, at)
			if err != nil {
				return nil, err
			}
			if len(raw) == 0 {
				return nil, errEmptySnapshot
			}
			if ts.Unix() != at.Unix() {
				return nil, &redirectSnapshotErr{ts: ts}
			}
			return raw, nil
		})
		var redir *redirectSnapshotErr
		if errors.As(err, &redir) {
			w.Header().Set("Cache-Control", "public, max-age=60")
			http.Redirect(w, r, "/api/distributions?at="+strconv.FormatInt(redir.ts.Unix(), 10), http.StatusFound)
			return
		}
		if errors.Is(err, errEmptySnapshot) {
			data, err = []byte(`{}`), nil
		}
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(data)
}

func intParam(r *http.Request, key string, def, maxV int) (int, bool) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, false
	}
	return min(n, maxV), true
}

func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	limit, ok := intParam(r, "limit", 50, 200)
	cat := r.URL.Query().Get("category")
	if !ok || !categories[cat] {
		bad(w, "bad limit or category")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available here")
		return
	}
	s.serveCached(w, r, s.hot, fmt.Sprintf("recent:%s:%d", cat, limit), "public, max-age=10", func(ctx context.Context) (any, error) {
		ts, err := s.st.Recent(ctx, cat, limit)
		if err != nil {
			return nil, err
		}
		out := make([]wire.Torrent, len(ts))
		for i, t := range ts {
			out[i] = wire.FromTorrent(t, false)
		}
		return out, nil
	})
}

func (s *Server) handleTop(w http.ResponseWriter, r *http.Request) {
	limit, ok := intParam(r, "limit", 20, 100)
	if !ok {
		bad(w, "bad limit")
		return
	}
	s.serveCached(w, r, s.hot, fmt.Sprintf("top:%d", limit), "public, max-age=60", func(ctx context.Context) (any, error) {
		ts, err := s.st.Top(ctx, limit)
		if err != nil {
			return nil, err
		}
		out := make([]wire.Torrent, len(ts))
		for i, t := range ts {
			out[i] = wire.FromTorrent(t, false)
		}
		return out, nil
	})
}

func (s *Server) handleSeriesBatch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	metrics := q["metric"]
	if len(metrics) == 0 || len(metrics) > 16 {
		bad(w, "1-16 metric parameters required")
		return
	}
	for _, m := range metrics {
		if !agg.KnownMetric(m) {
			bad(w, "unknown metric")
			return
		}
	}
	rg := q.Get("range")
	if rg == "" {
		rg = "48h"
	}
	d, ok := ranges[rg]
	if !ok {
		bad(w, "range must be 1h, 6h, 24h or 48h")
		return
	}
	seen := make(map[string]json.RawMessage, len(metrics))
	out := make([]json.RawMessage, 0, len(metrics))
	for _, m := range metrics {
		raw, ok := seen[m]
		if !ok {
			b, err := s.cachedSeriesJSON(r.Context(), m, rg, d)
			if err != nil {
				if r.Context().Err() != nil {
					return
				}
				serverError(w)
				return
			}
			raw = json.RawMessage(bytes.TrimSpace(b))
			seen[m] = raw
		}
		out = append(out, raw)
	}
	writeJSON(w, "public, max-age=60", out)
}

func (s *Server) handleTorrent(w http.ResponseWriter, r *http.Request) {
	ih, err := krpc.ParseHexID(strings.ToLower(r.PathValue("infohash")))
	if err != nil {
		bad(w, "infohash must be 40 hex characters")
		return
	}
	b, err := s.hot.getBytes(r.Context(), "torrent:"+ih.String(), func(ctx context.Context) ([]byte, error) {
		t, err := s.st.Get(ctx, ih)
		if err != nil {
			return nil, err
		}
		if t == nil {
			return nil, errNotFound
		}
		raw, err := json.Marshal(wire.FromTorrent(*t, true))
		if err != nil {
			return nil, err
		}
		return append(raw, '\n'), nil
	})
	if errors.Is(err, errNotFound) {
		w.Header().Set("Cache-Control", "public, max-age=60")
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(b)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	limit, ok := intParam(r, "limit", 50, 100)
	cat := query.Get("category")
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(query.Get("ext"))), ".")
	if ext != "" && !extPattern.MatchString(ext) {
		bad(w, "invalid ext filter")
		return
	}
	var minSize, maxSize int64
	if raw := strings.TrimSpace(query.Get("min_size")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			bad(w, "min_size must be a non-negative integer")
			return
		}
		minSize = v
	}
	if raw := strings.TrimSpace(query.Get("max_size")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			bad(w, "max_size must be a non-negative integer")
			return
		}
		maxSize = v
	}
	if minSize > 0 && maxSize > 0 && minSize > maxSize {
		bad(w, "min_size cannot exceed max_size")
		return
	}
	scraped := false
	switch strings.ToLower(strings.TrimSpace(query.Get("scraped"))) {
	case "", "0", "false":
	case "1", "true":
		scraped = true
	default:
		bad(w, "scraped must be 0 or 1")
		return
	}
	hasFilters := cat != "" || ext != "" || minSize > 0 || maxSize > 0 || scraped
	if (!hasFilters && q == "") || badQuery(q) || !ok || !categories[cat] {
		bad(w, "q must be 1-200 printable characters or provide a filter")
		return
	}
	if cat == wire.AdultCategory {
		bad(w, "the adult category is not available here")
		return
	}
	ts, ok := s.runSearch(w, r, store.SearchOpts{
		Query: q, Category: cat, Ext: ext, MinSize: minSize, MaxSize: maxSize, Scraped: scraped, Limit: limit,
	})
	if !ok {
		return
	}
	out := make([]wire.Torrent, 0, len(ts))
	for _, t := range ts {
		out = append(out, wire.FromTorrent(t, false))
	}
	writeJSON(w, "public, max-age=30", out)
}

// runSearch runs a search under the per-visitor limit and the concurrency cap,
// answering 429 or 503 itself (and returning false) when it cannot.
func (s *Server) runSearch(w http.ResponseWriter, r *http.Request, opts store.SearchOpts) ([]store.Torrent, bool) {
	if !s.limiter.allow(visitorKey(r), time.Now()) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many searches; slow down", http.StatusTooManyRequests)
		return nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.searchTimeout)
	defer cancel()
	select {
	case s.searchSem <- struct{}{}:
		defer func() { <-s.searchSem }()
	case <-ctx.Done():
		busy(w)
		return nil, false
	}
	ts, err := s.st.SearchFiltered(ctx, opts)
	if err != nil {
		if ctx.Err() != nil && r.Context().Err() == nil {
			busy(w)
			return nil, false
		}
		serverError(w)
		return nil, false
	}
	return ts, true
}

// badQuery reports a search term that is too long or carries control
// characters (NUL, ESC, CR/LF…) or invalid UTF-8, which no real title
// contains; they are refused with 400 before reaching the search index.
func badQuery(q string) bool {
	if len(q) > 200 || !utf8.ValidString(q) {
		return true
	}
	for _, r := range q {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func sameOriginIfPresent(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if orig := r.Header.Get("Origin"); orig != "" {
		u, err := url.Parse(orig)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, r.Host) ||
			u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return true
}

// reportDedup drops repeat reports of the same infohash and reason for a few
// minutes, so a script cannot bloat the inbox with copies of one report. It is
// keyed on the torrent only: visitor keys (derived from addresses) must never
// be held longer than visitorTTL.
const (
	reportDedupCap = 4096
	reportDedupTTL = 10 * time.Minute
)

type reportDeduper struct {
	mu  sync.Mutex
	lru *simplelru.LRU[string, time.Time]
}

func newReportDeduper() *reportDeduper {
	lru, _ := simplelru.NewLRU[string, time.Time](reportDedupCap, nil)
	return &reportDeduper{lru: lru}
}

func (d *reportDeduper) seen(ih krpc.ID, reason string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.lru.Get(ih.String() + "\x00" + reason)
	return ok && now.Sub(at) < reportDedupTTL
}

func (d *reportDeduper) mark(ih krpc.ID, reason string, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lru.Add(ih.String()+"\x00"+reason, now)
}

// handleReport records a visitor's report of a stored torrent for the
// operator, who can then add it to the denylist. The store also preserves
// the torrent's metadata and classification rules version, never visitor data.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Browsers send Sec-Fetch-Site and Origin; a report from another site's
	// page is refused so a third party cannot file reports through visitors.
	if !sameOriginIfPresent(r) {
		http.Error(w, "reports must come from this site", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	ih, err := krpc.ParseHexID(strings.ToLower(q.Get("infohash")))
	reason := q.Get("reason")
	if err != nil || !reportReasons[reason] {
		bad(w, "infohash must be 40 hex characters and reason one of abuse, adult, other")
		return
	}
	key := visitorKey(r)
	now := time.Now()
	if !s.reports.allow(key, now) {
		w.Header().Set("Retry-After", "20")
		http.Error(w, "too many reports; slow down", http.StatusTooManyRequests)
		return
	}
	if s.reportDedup.seen(ih, reason, now) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.reportBudget.Allow() {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many reports; slow down", http.StatusTooManyRequests)
		return
	}
	n, err := s.st.Report(r.Context(), ih, reason, now)
	if err != nil {
		serverError(w)
		return
	}
	if n == 0 {
		http.NotFound(w, r)
		return
	}
	s.reportDedup.mark(ih, reason, now)
	slog.Info("torrent reported", "infohash", ih.String(), "reason", reason, "count", n)
	w.WriteHeader(http.StatusNoContent)
}

func isTwoLetterCode(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

func isASNShorthand(s string) bool {
	if len(s) < 3 || !strings.HasPrefix(strings.ToUpper(s), "AS") {
		return false
	}
	for _, c := range s[2:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *Server) staticHandler() http.Handler {
	files := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Add("Vary", "User-Agent")
			w.Header().Add("Vary", "Accept")
			if isTerminalClient(r) && (s.cfg.Ready == nil || s.cfg.Ready()) {
				only(s.handleTerminalHome, "plain", "width")(w, r)
				return
			}
		}
		if isTerminalClient(r) && (s.cfg.Ready == nil || s.cfg.Ready()) {
			trimmed := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
			if isTwoLetterCode(trimmed) {
				w.Header().Add("Vary", "User-Agent")
				w.Header().Add("Vary", "Accept")
				r2 := r.Clone(r.Context())
				r2.SetPathValue("code", trimmed)
				only(s.handleTerminalCountry, "plain")(w, r2)
				return
			}
			if isASNShorthand(trimmed) {
				w.Header().Add("Vary", "User-Agent")
				w.Header().Add("Vary", "Accept")
				r2 := r.Clone(r.Context())
				r2.SetPathValue("asn", trimmed)
				only(s.handleTerminalAS, "plain")(w, r2)
				return
			}
		}
		// API clients and monitors must see a 404, not the SPA page with a 200.
		if u := r.URL.Path; u == "/api" || strings.HasPrefix(u, "/api/") || u == "/ws" || strings.HasPrefix(u, "/ws/") {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"not found"}` + "\n"))
			return
		}
		if _, err := fs.Stat(s.static, "index.html"); err != nil {
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Estudely DHT Tracker</title><p>Estudely DHT Tracker: frontend not built — run scripts/build.sh</p>`))
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" || p == "." {
			p = "index.html"
		}
		if r.URL.Path == embedPath {
			p = "embed.html"
		}
		if p == "lab" {
			p = "lab.html"
		}
		if st, err := fs.Stat(s.static, p); err == nil && st.IsDir() {
			// Never list a directory (such as /assets/) of build files.
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(s.static, p); err != nil {
			if path.Ext(p) != "" {
				// A missing file (e.g. an old /assets/*.js), not a route.
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			p = "index.html" // client-side route
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if p == "index.html" || r.URL.Path == embedPath || p == "lab.html" {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			if p != "index.html" {
				r2.URL.Path = "/" + p
			}
			files.ServeHTTP(w, r2)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// visitorKey identifies a visitor for rate limiting. It is held in memory
// only and never logged. An IPv6 client controls at least a /64, so every
// address in one /64 shares a key.
//
// CF-Connecting-IP names the visitor only when the request arrives from the
// local tunnel connector (a loopback peer): anyone able to reach the port
// directly could otherwise pick any key and dodge every limit.
func visitorKey(r *http.Request) string {
	ip := clientAddr(r)
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

type visitor struct {
	lim  *rate.Limiter
	last time.Time
}

const maxVisitors = 65536

type visitors struct {
	mu     sync.Mutex
	lru    *simplelru.LRU[string, *visitor]
	perMin int
}

func newVisitors(perMin int) *visitors {
	lru, _ := simplelru.NewLRU[string, *visitor](maxVisitors, nil)
	return &visitors{lru: lru, perMin: perMin}
}

func (v *visitors) len() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lru.Len()
}

func (v *visitors) allow(key string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	x, ok := v.lru.Get(key)
	if !ok {
		x = &visitor{lim: rate.NewLimiter(rate.Every(time.Minute/time.Duration(v.perMin)), max(1, v.perMin/3))}
		v.lru.Add(key, x)
	}
	x.last = now
	return x.lim.AllowN(now, 1)
}

// Visitor keys are held at most visitorTTL: an entry idle for visitorIdle is
// dropped by the next sweep, which runs every visitorSweep. By then its token
// bucket has refilled (the burst refills in 20 s), so dropping it is harmless.
const (
	visitorTTL   = time.Minute
	visitorSweep = 10 * time.Second
	visitorIdle  = visitorTTL - visitorSweep
)

func (v *visitors) sweep(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for {
		k, x, ok := v.lru.GetOldest()
		if !ok || now.Sub(x.last) < visitorIdle {
			return
		}
		v.lru.Remove(k)
	}
}

func (v *visitors) sweepLoop(ctx context.Context) {
	t := time.NewTicker(visitorSweep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			v.sweep(now)
		}
	}
}
