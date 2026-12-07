package traffic

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Entry is one access-log line. It is the only place a visitor's address is
// written anywhere, and it deliberately holds no path, query, cookie or body:
// Route is the matched route pattern (for example "GET /api/search" or
// "GET /api/torrent/{infohash}"), so search terms, hashed phrases and the
// infohash of a report never sit next to an address.
type Entry struct {
	Time    string `json:"t"`
	IP      string `json:"ip"`
	Method  string `json:"m"`
	Route   string `json:"route"`
	Group   string `json:"group"`
	Status  int    `json:"status"`
	Bytes   int64  `json:"bytes"`
	Ms      int64  `json:"ms"`
	UA      string `json:"ua,omitempty"`
	Referer string `json:"ref,omitempty"` // host only
	Country string `json:"cc,omitempty"`
}

// LogConfig bounds the access log. Files are data/access/YYYY-MM-DD.jsonl
// (UTC), mode 0600 in a 0700 directory, kept Retention days and capped in
// bytes per day and for the whole directory so a request flood cannot fill
// the disk the database lives on. Lines over a cap are dropped and counted.
type LogConfig struct {
	Dir         string
	RetainDays  int
	MaxDayBytes int64
	MaxDirBytes int64
}

// DefaultLogConfig is seven days, at most 256 MiB a day and 1 GiB in all.
func DefaultLogConfig(dir string) LogConfig {
	return LogConfig{Dir: dir, RetainDays: 7, MaxDayBytes: 256 << 20, MaxDirBytes: 1 << 30}
}

type accessLog struct {
	cfg     LogConfig
	ch      chan Entry
	dropped atomic.Int64

	// Owned by the writer goroutine.
	day      string
	f        *os.File
	dayBytes int64
	dirBytes int64
}

const logQueue = 8192

func newAccessLog(cfg LogConfig) *accessLog {
	return &accessLog{cfg: cfg, ch: make(chan Entry, logQueue)}
}

// enqueue never blocks a request: a full queue drops the line.
func (l *accessLog) enqueue(e Entry) {
	select {
	case l.ch <- e:
	default:
		l.dropped.Add(1)
	}
}

// takeDropped returns and resets the number of dropped lines.
func (l *accessLog) takeDropped() int64 { return l.dropped.Swap(0) }

// run writes queued lines until done is closed, then drains the queue.
func (l *accessLog) run(done <-chan struct{}) {
	if err := os.MkdirAll(l.cfg.Dir, 0o700); err != nil {
		slog.Warn("access log disabled", "err", err)
	}
	_ = os.Chmod(l.cfg.Dir, 0o700)
	l.prune(time.Now())
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	defer l.close()
	for {
		select {
		case e := <-l.ch:
			l.write(e)
		case now := <-prune.C:
			l.prune(now)
		case <-done:
			for {
				select {
				case e := <-l.ch:
					l.write(e)
				default:
					return
				}
			}
		}
	}
}

func (l *accessLog) close() {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

func (l *accessLog) write(e Entry) {
	day := e.Time[:10] // RFC 3339 UTC date
	if day != l.day {
		l.close()
		l.day = day
		l.dayBytes = 0
		f, err := os.OpenFile(filepath.Join(l.cfg.Dir, day+".jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			slog.Warn("access log open failed", "err", err)
		} else {
			l.f = f
			if st, err := f.Stat(); err == nil {
				l.dayBytes = st.Size()
			}
		}
	}
	if l.f == nil {
		l.dropped.Add(1)
		return
	}
	line, err := json.Marshal(e) // escapes control characters: no log injection
	if err != nil {
		l.dropped.Add(1)
		return
	}
	line = append(line, '\n')
	n := int64(len(line))
	if l.dayBytes+n > l.cfg.MaxDayBytes || l.dirBytes+n > l.cfg.MaxDirBytes {
		l.dropped.Add(1)
		return
	}
	if _, err := l.f.Write(line); err != nil {
		l.dropped.Add(1)
		return
	}
	l.dayBytes += n
	l.dirBytes += n
}

// prune deletes day files older than the retention window (by file name)
// and recounts the directory size.
func (l *accessLog) prune(now time.Time) {
	entries, err := os.ReadDir(l.cfg.Dir)
	if err != nil {
		return
	}
	oldest := now.UTC().AddDate(0, 0, -(l.cfg.RetainDays - 1)).Format(time.DateOnly)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok && !e.IsDir() {
			if _, err := time.Parse(time.DateOnly, name); err == nil {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	var total int64
	for _, name := range names {
		path := filepath.Join(l.cfg.Dir, name+".jsonl")
		if name < oldest {
			if err := os.Remove(path); err != nil {
				slog.Warn("access log prune failed", "err", err)
			}
			continue
		}
		if st, err := os.Stat(path); err == nil {
			total += st.Size()
		}
	}
	l.dirBytes = total
}
