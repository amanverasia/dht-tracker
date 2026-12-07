package agg

import (
	"sort"
	"unicode"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

func classifyScript(name string) string {
	var counts [8]int64
	names := [8]string{"Latin", "Cyrillic", "CJK", "Hangul", "Arabic", "Devanagari", "Other", "Numeric"}
	hasLetters := false
	for _, r := range name {
		switch {
		case !unicode.IsLetter(r):
			if unicode.IsDigit(r) {
				counts[7]++
			}
		case unicode.In(r, unicode.Latin):
			hasLetters = true
			counts[0]++
		case unicode.In(r, unicode.Cyrillic):
			hasLetters = true
			counts[1]++
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana):
			hasLetters = true
			counts[2]++
		case unicode.In(r, unicode.Hangul):
			hasLetters = true
			counts[3]++
		case unicode.In(r, unicode.Arabic):
			hasLetters = true
			counts[4]++
		case unicode.In(r, unicode.Devanagari):
			hasLetters = true
			counts[5]++
		default:
			hasLetters = true
			counts[6]++
		}
	}
	if !hasLetters {
		return "Numeric"
	}
	bestIdx := 0
	for i := 1; i < 7; i++ {
		if counts[i] > counts[bestIdx] {
			bestIdx = i
		}
	}
	return names[bestIdx]
}

// ScriptCounts classifies non-masked torrent titles by their dominant Unicode
// writing system.
func ScriptCounts(rows []store.NameRow) []wire.Bucket {
	m := map[string]int64{}
	for _, r := range rows {
		m[classifyScript(r.Name)]++
	}
	out := make([]wire.Bucket, 0, len(m))
	for k, n := range m {
		out = append(out, wire.Bucket{Key: k, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	return out
}
