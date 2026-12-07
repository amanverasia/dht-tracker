package vitals

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSample(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	os.WriteFile(db, make([]byte, 1000), 0o644)
	os.WriteFile(db+"-wal", make([]byte, 500), 0o644)
	s := New(db)
	now := time.Now()
	s.Sample(now)
	v := s.Sample(now.Add(time.Second))
	if v["db_bytes"] != 1500 || v["goroutines"] < 1 || v["rss_bytes"] <= 0 || v["cpu_pct"] < 0 {
		t.Fatalf("vitals = %v", v)
	}
}
