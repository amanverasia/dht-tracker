package metadata_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

func enc(t *testing.T, v map[string]any) []byte {
	b, err := bencode.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSingleFile(t *testing.T) {
	info, err := metadata.Parse(enc(t, map[string]any{"name": "a.iso", "length": int64(42)}))
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "a.iso" || info.Size != 42 || info.FileCount != 1 || info.Files[0].Path != "a.iso" {
		t.Fatalf("info = %+v", info)
	}
}

func TestParseMultiFileSkipsPadding(t *testing.T) {
	info, err := metadata.Parse(enc(t, map[string]any{
		"name": "Album",
		"files": []any{
			map[string]any{"length": int64(10), "path": []any{"CD1", "01.flac"}},
			map[string]any{"length": int64(5), "path": []any{".pad", "5"}, "attr": "p"},
			map[string]any{"length": int64(20), "path": []any{"wrong.flac"}, "path.utf-8": []any{"CD1", "02.flac"}},
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != 30 || info.FileCount != 2 {
		t.Fatalf("size=%d count=%d", info.Size, info.FileCount)
	}
	if info.Files[0].Path != "CD1/01.flac" || info.Files[1].Path != "CD1/02.flac" {
		t.Fatalf("files = %+v", info.Files)
	}
}

func TestParseCapsStoredFiles(t *testing.T) {
	files := make([]any, 1500)
	for i := range files {
		files[i] = map[string]any{"length": int64(1), "path": []any{"f"}}
	}
	info, err := metadata.Parse(enc(t, map[string]any{"name": "many", "files": files}))
	if err != nil {
		t.Fatal(err)
	}
	if info.FileCount != 1500 || len(info.Files) != metadata.MaxFiles || info.Size != 1500 {
		t.Fatalf("count=%d stored=%d size=%d", info.FileCount, len(info.Files), info.Size)
	}
}

func TestParseSanitizesNames(t *testing.T) {
	info, err := metadata.Parse(enc(t, map[string]any{"name": "bad\xff\xfename\x00\x07.mkv", "length": int64(1)}))
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(info.Name) || info.Name != "bad�name.mkv" {
		t.Fatalf("name = %q", info.Name)
	}
}

// Names and paths in GBK (common in older Chinese clients) are decoded rather
// than turned into replacement characters, so they display and the safety
// checks can read them. Bytes that are not GBK either still fall back.
func TestParseDecodesGBK(t *testing.T) {
	info, err := metadata.Parse(enc(t, map[string]any{
		"name": "\xd6\xd0\xce\xc4\xb5\xe7\xd3\xb0 \xba\xcf\xbc\xaf",
		"files": []any{
			map[string]any{"length": int64(1), "path": []any{"\xb5\xda01\xbc\xaf.mp4"}},
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "中文电影 合集" || info.Files[0].Path != "第01集.mp4" {
		t.Fatalf("name = %q, path = %q", info.Name, info.Files[0].Path)
	}
}

func TestParseStripsC1AndFormatCharacters(t *testing.T) {
	// C1 controls (U+0085, U+009B), bidi override/isolate, zero-width space,
	// BOM, soft hyphen and line separator all go; ZWJ and ZWNJ stay.
	raw := "a\u0085b\u009bc\u202Egpj.exe\u202C\u2066d\u2069\u200Be\uFEFFf\u00ADg\u2028h" +
		"\U0001F468\u200D\U0001F469 \u0645\u200C\u06CC"
	info, err := metadata.Parse(enc(t, map[string]any{"name": raw, "length": int64(1)}))
	if err != nil {
		t.Fatal(err)
	}
	want := "abcgpj.exedefgh\U0001F468\u200D\U0001F469 \u0645\u200C\u06CC"
	if info.Name != want {
		t.Fatalf("name = %q, want %q", info.Name, want)
	}
}

func TestParseRejects(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte("i1e"),
		enc(t, map[string]any{"length": int64(1)}),                                              // no name
		enc(t, map[string]any{"name": "x"}),                                                     // no length/files
		enc(t, map[string]any{"name": "x", "length": int64(-1)}),                                // negative
		enc(t, map[string]any{"name": "x", "files": []any{"notadict"}}),                         // bad file
		enc(t, map[string]any{"name": "x", "files": []any{map[string]any{"length": int64(1)}}}), // no path
	} {
		if _, err := metadata.Parse(raw); !errors.Is(err, metadata.ErrInvalid) {
			t.Errorf("Parse(%q) err = %v, want ErrInvalid", raw, err)
		}
	}
}

func TestLimitTruncatesNamesAndPaths(t *testing.T) {
	long := strings.Repeat("é", 1<<20) // a 2 MB name
	in := &metadata.Info{Name: long, Size: 3, FileCount: 5000, Files: []metadata.File{{Path: "short/a.mkv", Size: 1}}}
	for i := 0; i < metadata.MaxFiles-1; i++ {
		in.Files = append(in.Files, metadata.File{Path: strings.Repeat("p", 4000), Size: 1})
	}
	out := metadata.Limit(in)
	if n := utf8.RuneCountInString(out.Name); n != metadata.MaxNameRunes || !strings.HasSuffix(out.Name, "…") {
		t.Fatalf("name: %d runes, suffix %q", n, out.Name[len(out.Name)-6:])
	}
	if out.Files[0].Path != "short/a.mkv" {
		t.Fatalf("short path changed: %q", out.Files[0].Path)
	}
	total := 0
	for _, f := range out.Files {
		if utf8.RuneCountInString(f.Path) > metadata.MaxPathRunes {
			t.Fatalf("path of %d runes kept", utf8.RuneCountInString(f.Path))
		}
		total += len(f.Path)
	}
	if total > metadata.MaxPathBytes {
		t.Fatalf("stored %d path bytes, cap %d", total, metadata.MaxPathBytes)
	}
	if out.FileCount != 5000 || out.Size != 3 {
		t.Fatalf("count/size changed: %d %d", out.FileCount, out.Size)
	}
	if in.Name != long || len(in.Files[1].Path) != 4000 {
		t.Fatal("Limit modified its input")
	}
	short := &metadata.Info{Name: "Ubuntu", Files: []metadata.File{{Path: "Ubuntu", Size: 1}}}
	if got := metadata.Limit(short); got.Name != "Ubuntu" || got.Files[0].Path != "Ubuntu" {
		t.Fatalf("short info changed: %+v", got)
	}
}
