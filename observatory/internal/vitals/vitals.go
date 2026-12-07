// Package vitals samples the process's own resource use for the Crawler panel.
package vitals

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Sampler struct {
	db      string
	start   time.Time
	lastCPU time.Duration
	lastAt  time.Time
}

func New(dbPath string) *Sampler { return &Sampler{db: dbPath, start: time.Now()} }

func cpuTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func rss() float64 {
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if pages, err := strconv.ParseFloat(f[1], 64); err == nil {
				return pages * float64(os.Getpagesize())
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.Sys)
}

func size(p string) float64 {
	if fi, err := os.Stat(p); err == nil {
		return float64(fi.Size())
	}
	return 0
}

func (s *Sampler) Sample(now time.Time) map[string]float64 {
	cpu := cpuTime()
	pct := 0.0
	if !s.lastAt.IsZero() && now.After(s.lastAt) {
		pct = 100 * float64(cpu-s.lastCPU) / float64(now.Sub(s.lastAt))
	}
	s.lastCPU, s.lastAt = cpu, now
	return map[string]float64{
		"cpu_pct":    pct,
		"rss_bytes":  rss(),
		"db_bytes":   size(s.db) + size(s.db+"-wal"),
		"goroutines": float64(runtime.NumGoroutine()),
		"uptime_s":   now.Sub(s.start).Seconds(),
	}
}
