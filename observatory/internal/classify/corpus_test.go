package classify

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

// corpusCase is one labelled row of testdata/corpus.tsv.
type corpusCase struct {
	line  int
	label string // safe, adult or blocked
	name  string
	files []metadata.File
	note  string
}

func loadCorpus(t *testing.T) []corpusCase {
	t.Helper()
	f, err := os.Open("testdata/corpus.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	field := func(s string) string {
		if rest, ok := strings.CutPrefix(s, "b64:"); ok {
			b, err := base64.StdEncoding.DecodeString(rest)
			if err != nil {
				t.Fatalf("bad base64 %q: %v", s, err)
			}
			return string(b)
		}
		return s
	}
	var out []corpusCase
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 4 {
			t.Fatalf("corpus line %d: %d columns, want 4", n, len(cols))
		}
		c := corpusCase{line: n, label: cols[0], name: field(cols[1]), note: cols[3]}
		if c.label != "safe" && c.label != "adult" && c.label != "blocked" {
			t.Fatalf("corpus line %d: unknown label %q", n, c.label)
		}
		if files := field(cols[2]); files != "" {
			for _, p := range strings.Split(files, "|") {
				if k, ok := strings.CutPrefix(p, "@"); ok {
					count, err := strconv.Atoi(k)
					if err != nil {
						t.Fatalf("corpus line %d: bad filler %q", n, p)
					}
					for i := 0; i < count; i++ {
						c.files = append(c.files, metadata.File{Path: fmt.Sprintf("fill/%03d.jpg", len(c.files)), Size: 1})
					}
					continue
				}
				c.files = append(c.files, metadata.File{Path: p, Size: 1})
			}
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCorpus checks every labelled verdict: "safe" is neither adult nor
// blocked, "adult" is adult and not blocked, "blocked" is blocked. Any change
// fails, so a rule change that trades precision for recall (or back) is seen.
// Run with -v for precision and recall of each check.
func TestCorpus(t *testing.T) {
	cases := loadCorpus(t)
	if len(cases) < 100 {
		t.Fatalf("corpus has %d cases; expected at least 100", len(cases))
	}
	type score struct{ tp, fp, fn int }
	var mask, block score
	files := 0
	for _, c := range cases {
		adult, blocked := IsAdult(c.name, c.files), Blocked(c.name, c.files)
		files = max(files, len(c.files))
		switch c.label {
		case "adult":
			if adult {
				mask.tp++
			} else {
				mask.fn++
			}
		case "safe":
			if adult {
				mask.fp++
			}
		}
		switch {
		case c.label == "blocked" && blocked:
			block.tp++
		case c.label == "blocked":
			block.fn++
		case blocked:
			block.fp++
		}
		// A blocked row's adult verdict is not part of its label.
		wrongAdult := c.label != "blocked" && adult != (c.label == "adult")
		if wrongAdult || blocked != (c.label == "blocked") {
			t.Errorf("corpus line %d (%s, %s): IsAdult = %v, Blocked = %v", c.line, c.label, c.note, adult, blocked)
		}
	}
	if files <= 50 {
		t.Errorf("corpus has no case with more than 50 files")
	}
	ratio := func(a, b int) float64 {
		if b == 0 {
			return 1
		}
		return float64(a) / float64(b)
	}
	for _, s := range []struct {
		name string
		score
	}{{"adult mask", mask}, {"block", block}} {
		t.Logf("%s: precision %.3f, recall %.3f (tp %d, fp %d, fn %d)", s.name,
			ratio(s.tp, s.tp+s.fp), ratio(s.tp, s.tp+s.fn), s.tp, s.fp, s.fn)
	}
}
