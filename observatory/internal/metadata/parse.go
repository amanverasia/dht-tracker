package metadata

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
)

const MaxFiles = 1000

type File struct {
	Path string
	Size int64
}

// Info is the part of an info dictionary we keep. Files holds at most
// MaxFiles entries; FileCount is the true count.
type Info struct {
	Name      string
	Size      int64
	FileCount int
	Files     []File
}

func Parse(raw []byte) (*Info, error) {
	v, err := bencode.Decode(raw)
	d, ok := v.(map[string]any)
	if err != nil || !ok {
		return nil, fmt.Errorf("%w: info is not a dict", ErrInvalid)
	}
	name := clean(pick(d, "name.utf-8", "name"))
	if name == "" {
		return nil, fmt.Errorf("%w: no name", ErrInvalid)
	}
	info := &Info{Name: name}
	if length, ok := d["length"].(int64); ok {
		if length < 0 {
			return nil, fmt.Errorf("%w: negative length", ErrInvalid)
		}
		info.Size, info.FileCount = length, 1
		info.Files = []File{{Path: name, Size: length}}
		return info, nil
	}
	files, ok := d["files"].([]any)
	if !ok || len(files) == 0 {
		return nil, fmt.Errorf("%w: no length or files", ErrInvalid)
	}
	for _, f := range files {
		fd, ok := f.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: file entry is not a dict", ErrInvalid)
		}
		l, ok := fd["length"].(int64)
		if !ok || l < 0 || info.Size > math.MaxInt64-l {
			return nil, fmt.Errorf("%w: bad file length", ErrInvalid)
		}
		parts, ok := fd["path.utf-8"].([]any)
		if !ok {
			parts, ok = fd["path"].([]any)
		}
		if !ok || len(parts) == 0 {
			return nil, fmt.Errorf("%w: bad file path", ErrInvalid)
		}
		if attr, _ := fd["attr"].(string); strings.Contains(attr, "p") {
			continue // BEP 47 padding file
		}
		segs := make([]string, 0, len(parts))
		for _, p := range parts {
			s, ok := p.(string)
			if !ok {
				return nil, fmt.Errorf("%w: bad path segment", ErrInvalid)
			}
			segs = append(segs, clean(s))
		}
		info.Size += l
		info.FileCount++
		if len(info.Files) < MaxFiles {
			info.Files = append(info.Files, File{Path: strings.Join(segs, "/"), Size: l})
		}
	}
	return info, nil
}

func pick(d map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := d[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// clean makes s valid UTF-8 and strips characters that could corrupt logs
// or spoof how a name renders: C0 and C1 controls, DEL, line/paragraph
// separators and format characters (bidi overrides and isolates, zero-width
// spaces, BOM, soft hyphen). ZWNJ and ZWJ are kept because real scripts and
// emoji sequences need them.
func clean(s string) string {
	s = fromGBK(s)
	s = strings.ToValidUTF8(s, "\uFFFD")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\u200C' || r == '\u200D':
			return r
		case unicode.IsControl(r), r == '\u2028', r == '\u2029', unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

// fromGBK decodes s as GBK when it is not valid UTF-8 but is valid GBK
// holding at least one Han character, as names from older Chinese clients
// are. Anything else is returned unchanged.
func fromGBK(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	d, err := simplifiedchinese.GBK.NewDecoder().String(s)
	if err != nil || strings.ContainsRune(d, utf8.RuneError) {
		return s
	}
	for _, r := range d {
		if unicode.Is(unicode.Han, r) {
			return d
		}
	}
	return s
}

// Stored length caps. A valid torrent can carry a name of megabytes; it
// would be stored, indexed and sent to every viewer.
const (
	MaxNameRunes = 512
	MaxPathRunes = 1024
	MaxPathBytes = 256 << 10 // total path bytes kept per torrent
)

// Limit returns a copy of info fit for storing: the name and each path are
// truncated (ending in "…") and files beyond MaxPathBytes of paths are
// dropped. Size and FileCount are unchanged. Classify and safety-check the
// full info first, so a term past the cut still counts.
func Limit(info *Info) *Info {
	out := *info
	out.Name = Truncate(info.Name, MaxNameRunes)
	out.Files = make([]File, 0, len(info.Files))
	total := 0
	for _, f := range info.Files {
		f.Path = Truncate(f.Path, MaxPathRunes)
		if total += len(f.Path); total > MaxPathBytes {
			break
		}
		out.Files = append(out.Files, f)
	}
	return &out
}

// Truncate shortens s to at most n runes, ending in "…" when cut.
func Truncate(s string, n int) string {
	if len(s) <= n || n <= 0 { // fewer bytes than n means fewer runes too
		return s
	}
	cut, count := 0, 0 // cut: byte offset of rune n, keeping n-1 runes
	for i := range s {
		switch count {
		case n - 1:
			cut = i
		case n: // s has more than n runes
			return s[:cut] + "…"
		}
		count++
	}
	return s
}
