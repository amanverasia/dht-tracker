// Package denylist is the operator's override for single torrents: a text
// file of infohashes to mask or to drop, re-read while the process runs, so a
// leaked title can be hidden without a code change or a restart.
//
// The file holds one entry per line, "<40 hex infohash> block|mask", with
// "#" starting a comment. "mask" hides the title and file list everywhere a
// torrent is shown; "block" also deletes the stored row and refuses to store
// the torrent again.
package denylist

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

type Action uint8

const (
	None Action = iota
	Mask
	Block
)

// Parse reads entries from r. Lines it cannot read are counted in bad and
// skipped, so one typo does not drop every other entry.
func Parse(r io.Reader) (entries map[krpc.ID]Action, bad int) {
	entries, bad, _ = parse(r)
	return entries, bad
}

// maxLine bounds one line of the file; a longer one is a read error.
const maxLine = 1 << 20

// parse is Parse that also reports a read error (an over-long line or a
// failing reader), in which case the entries are incomplete and must not
// replace a good list.
func parse(r io.Reader) (entries map[krpc.ID]Action, bad int, err error) {
	entries = map[krpc.ID]Action{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		ih, err := krpc.ParseHexID(strings.ToLower(f[0]))
		var a Action
		if len(f) == 2 {
			a = map[string]Action{"block": Block, "mask": Mask}[strings.ToLower(f[1])]
		}
		if err != nil || a == None {
			bad++
			continue
		}
		entries[ih] = max(entries[ih], a)
	}
	return entries, bad, sc.Err()
}

// List is a denylist file and its current entries. A nil *List denies
// nothing.
type List struct {
	path      string
	entries   atomic.Pointer[map[krpc.ID]Action]
	overrides atomic.Pointer[map[krpc.ID]Action] // durable dashboard decisions, loaded from SQLite
	mu        sync.Mutex                         // serialises Reload
	loaded    bool                               // the file existed at the last Reload
	mod       time.Time
	size      int64
}

func New(path string) *List { return &List{path: path} }

// Static returns a list with fixed entries and no file, for tests.
func Static(entries map[krpc.ID]Action) *List {
	l := &List{}
	l.entries.Store(&entries)
	return l
}

func (l *List) Lookup(ih krpc.ID) Action {
	if l == nil {
		return None
	}
	var action Action
	if m := l.entries.Load(); m != nil {
		action = (*m)[ih]
	}
	if m := l.overrides.Load(); m != nil {
		action = max(action, (*m)[ih])
	}
	return action
}

// Snapshot captures both sources for a consistent moderation page, including
// manual file entries that are not stored in SQLite. Callers own the copy.
func (l *List) Snapshot() map[krpc.ID]Action {
	out := make(map[krpc.ID]Action)
	if l == nil {
		return out
	}
	for _, entries := range []*map[krpc.ID]Action{l.entries.Load(), l.overrides.Load()} {
		if entries != nil {
			for ih, action := range *entries {
				out[ih] = max(out[ih], action)
			}
		}
	}
	return out
}

// SetOverrides replaces the dashboard decisions without changing file entries.
// The stronger action wins when a hash appears in both sources.
func (l *List) SetOverrides(entries map[krpc.ID]Action) {
	m := make(map[krpc.ID]Action, len(entries))
	for ih, action := range entries {
		m[ih] = action
	}
	l.overrides.Store(&m)
}

func (l *List) LookupHex(s string) Action {
	ih, err := krpc.ParseHexID(strings.ToLower(s))
	if err != nil {
		return None
	}
	return l.Lookup(ih)
}

// Blocked returns the infohashes marked block.
func (l *List) Blocked() []krpc.ID {
	var out []krpc.ID
	if l == nil {
		return nil
	}
	seen := make(map[krpc.ID]bool)
	if m := l.entries.Load(); m != nil {
		for ih, a := range *m {
			if a == Block {
				out = append(out, ih)
				seen[ih] = true
			}
		}
	}
	if m := l.overrides.Load(); m != nil {
		for ih, a := range *m {
			if a == Block && !seen[ih] {
				out = append(out, ih)
			}
		}
	}
	return out
}

// Reload re-reads the file if it changed since the last call. A file that
// is missing or cannot be read in full leaves the previous entries in place
// (and is reported), so a failed deploy or a truncated read never unmasks
// anything; to clear the list, empty the file. A file that never existed is
// an empty list.
func (l *List) Reload() (changed bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fi, err := os.Stat(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		if l.loaded {
			slog.Warn("denylist: file is missing; keeping the previous entries", "path", l.path)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if l.loaded && fi.ModTime().Equal(l.mod) && fi.Size() == l.size {
		return false, nil
	}
	f, err := os.Open(l.path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	m, bad, err := parse(f)
	if err != nil {
		return false, fmt.Errorf("denylist: reading %s: %w", l.path, err)
	}
	if bad > 0 {
		slog.Warn("denylist: skipped unreadable lines", "count", bad)
	}
	l.entries.Store(&m)
	l.loaded, l.mod, l.size = true, fi.ModTime(), fi.Size()
	return true, nil
}

// Run reloads the file every interval and whenever reload receives, calling
// changed after each reload that changed the list. It returns when ctx ends.
func (l *List) Run(ctx context.Context, every time.Duration, reload <-chan os.Signal, changed func()) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		case <-reload:
		}
		if ok, err := l.Reload(); err != nil {
			slog.Warn("denylist reload failed", "err", err)
		} else if ok {
			slog.Info("denylist reloaded")
			changed()
		}
	}
}

// The process-wide list consulted by Lookup and LookupHex.
var current atomic.Pointer[List]

// Use makes l the process-wide list.
func Use(l *List) { current.Store(l) }

func Lookup(ih krpc.ID) Action { return current.Load().Lookup(ih) }

func LookupHex(s string) Action { return current.Load().LookupHex(s) }
