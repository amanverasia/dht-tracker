package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/internal/krpc"
	"github.com/amanverasia/dht-tracker/internal/probe"
)

func main() {
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	web := flag.String("web", filepath.Join(filepath.Dir(executable), "index.html"), "path to the single-file web app")
	address := flag.String("listen", "127.0.0.1:8090", "loopback HTTP address")
	once := flag.Bool("once", false, "run one lookup and print its aggregate JSON")
	origin := flag.String("feed-origin", "", "HTTPS origin allowed to read the collector's periodic feed")
	interval := flag.Duration("interval", time.Minute, "time between probes in feed mode")
	flag.Parse()

	if *once {
		report, err := collect(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
			log.Fatal(err)
		}
		return
	}
	host, _, err := net.SplitHostPort(*address)
	if err != nil || host != "127.0.0.1" {
		log.Fatal("-listen must use 127.0.0.1 and a port")
	}
	if *origin != "" {
		parsed, err := url.Parse(*origin)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" ||
			parsed.User != nil || parsed.Path != "" || parsed.ForceQuery || parsed.RawQuery != "" || parsed.Fragment != "" || *interval < time.Minute {
			log.Fatal("use an HTTPS origin with no path and a feed interval of at least one minute")
		}
	}

	html, err := os.ReadFile(*web)
	if err != nil {
		log.Fatal(err)
	}
	var latest atomic.Pointer[probe.Report]
	if *origin != "" {
		go refresh(context.Background(), &latest, *interval)
	}
	mux := routes(html, *address, *origin, &latest, collect)
	log.Printf("DHT Tracker listening at http://%s", *address)
	server := &http.Server{Addr: *address, Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 24 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func collect(ctx context.Context) (probe.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	return probe.Run(ctx)
}

func refresh(ctx context.Context, latest *atomic.Pointer[probe.Report], interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	const ringSamples = 12
	activity := make([][krpc.RingSlices]int, 0, ringSamples)
	for {
		report, err := collect(ctx)
		if err != nil {
			log.Print("Feed lookup failed: ", err)
		} else {
			if len(activity) == ringSamples {
				copy(activity, activity[1:])
				activity = activity[:ringSamples-1]
			}
			activity = append(activity, report.Ring.Activity)
			for _, sample := range activity[:len(activity)-1] {
				for slice, count := range sample {
					report.Ring.Activity[slice] += count
				}
			}
			report.Ring.Samples = len(activity)
			latest.Store(&report)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func routes(html []byte, address, origin string, latest *atomic.Pointer[probe.Report], run func(context.Context) (probe.Report, error)) *http.ServeMux {
	mux := http.NewServeMux()
	local := origin == ""
	if local {
		html = bytes.Replace(html, []byte(`data-local="false"`), []byte(`data-local="true"`), 1)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(html)
	})
	if !local {
		mux.HandleFunc("GET /api/latest", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Vary", "Origin")
			if r.Header.Get("Origin") == origin {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			report := latest.Load()
			if report == nil {
				http.Error(w, "no snapshot available yet", http.StatusServiceUnavailable)
				return
			}
			writeReport(w, *report)
		})
		return mux
	}
	var busy sync.Mutex
	mux.HandleFunc("POST /api/probe", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address || r.Header.Get("X-DHT-Tracker") != "probe" ||
			(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+address) {
			http.Error(w, "use the local DHT Tracker page", http.StatusForbidden)
			return
		}
		if !busy.TryLock() {
			http.Error(w, "a lookup is already running", http.StatusTooManyRequests)
			return
		}
		defer busy.Unlock()
		report, err := run(r.Context())
		if err != nil {
			log.Print("Lookup failed: ", err)
			http.Error(w, "could not complete lookup", http.StatusBadGateway)
			return
		}
		writeReport(w, report)
	})
	return mux
}

func writeReport(w http.ResponseWriter, report probe.Report) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(report); err != nil {
		log.Print(fmt.Errorf("write report: %w", err))
	}
}
