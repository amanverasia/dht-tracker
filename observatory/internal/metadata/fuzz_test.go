package metadata_test

import (
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/classify"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

// FuzzParse fuzzes torrent info dictionaries fetched from untrusted peers,
// plus the classify/safety pass every accepted torrent goes through. Parsed
// results must keep their documented invariants (non-negative sizes, capped
// file list, true count never below the stored list). Seeds run under
// ordinary `go test ./...`; see `make fuzz` for real fuzzing.
func FuzzParse(f *testing.F) {
	f.Add([]byte("d6:lengthi42e4:name5:a.isoe"))
	f.Add([]byte("d5:filesld6:lengthi10e4:pathl3:CD17:01.flaceee4:name5:Albume"))
	f.Add([]byte("d4:name7:bad.iso6:lengthi-1ee"))
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := metadata.Parse(data)
		if err != nil {
			return
		}
		if info.Name == "" || info.Size < 0 {
			t.Fatalf("Parse(%q) = %+v", data, info)
		}
		if len(info.Files) > metadata.MaxFiles || info.FileCount < len(info.Files) {
			t.Fatalf("Parse(%q): %d files stored, count %d", data, len(info.Files), info.FileCount)
		}
		for _, file := range info.Files {
			if file.Size < 0 {
				t.Fatalf("Parse(%q): negative file size in %+v", data, info)
			}
		}
		// The full, unlimited info is classified and safety-checked before
		// Limit truncates it for storage (see metadata.Limit).
		_ = classify.Classify(info.Name, info.Files)
		_ = classify.IsAdult(info.Name, info.Files)
		_ = classify.Blocked(info.Name, info.Files)
		limited := metadata.Limit(info)
		if limited.Size != info.Size || limited.FileCount != info.FileCount {
			t.Fatalf("Limit changed size/count: %+v -> %+v", info, limited)
		}
	})
}
