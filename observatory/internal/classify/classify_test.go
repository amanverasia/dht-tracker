package classify

import (
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name  string
		files []metadata.File
		want  string
	}{
		{"Some.Movie.2026.1080p.WEB-DL", []metadata.File{{Path: "Some.Movie.mkv", Size: 4 << 30}, {Path: "poster.jpg", Size: 200 << 10}, {Path: "movie.nfo", Size: 1 << 10}}, Video},
		{"Artist - Album (2026) [FLAC]", []metadata.File{{Path: "01.flac", Size: 30 << 20}, {Path: "02.flac", Size: 30 << 20}, {Path: "cover.jpg", Size: 1 << 20}}, Audio},
		{"Big Game - FitGirl Repack", []metadata.File{{Path: "setup.exe", Size: 5 << 20}, {Path: "data-01.bin", Size: 4 << 30}}, Games},
		{"ubuntu-26.04-desktop-amd64.iso", []metadata.File{{Path: "ubuntu-26.04-desktop-amd64.iso", Size: 5 << 30}}, Software},
		{"Learning Go", []metadata.File{{Path: "learning-go.epub", Size: 5 << 20}}, Books},
		{"Analysis of Algorithms", []metadata.File{{Path: "analysis.pdf", Size: 5 << 20}}, Books},
		{"Holiday Photos", []metadata.File{{Path: "a.jpg", Size: 5 << 20}, {Path: "b.png", Size: 5 << 20}}, Images},
		{"backup", []metadata.File{{Path: "backup.7z", Size: 1 << 30}}, Archives},
		{"Something XXX 1080p", []metadata.File{{Path: "clip.mp4", Size: 1 << 30}}, Adult},
		{"mystery", []metadata.File{{Path: "blob.xyz", Size: 1 << 20}}, Other},
		{"empty", nil, Other},
	}
	for _, c := range cases {
		if got := Classify(c.name, c.files); got != c.want {
			t.Errorf("Classify(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDominantExt(t *testing.T) {
	files := []metadata.File{{Path: "movie.MKV", Size: 4 << 30}, {Path: "subs.srt", Size: 1 << 10}, {Path: "poster.jpg", Size: 1 << 20}, {Path: "noext", Size: 5 << 30}}
	if got := DominantExt(files); got != "mkv" {
		t.Fatalf("DominantExt = %q, want mkv", got)
	}
	if DominantExt(nil) != "" || DominantExt([]metadata.File{{Path: "README", Size: 1}}) != "" {
		t.Fatal("expected empty")
	}
}

// Console releases ship as console image formats rather than repacks, so
// they were filed under other (#60).
func TestClassifyConsoleGames(t *testing.T) {
	for _, ext := range []string{"nsp", "nsz", "xci", "xcz", "3ds", "cia", "wbfs"} {
		files := []metadata.File{{Path: "Some Game [0100ABCD]." + ext, Size: 6 << 30}, {Path: "readme.txt", Size: 1 << 10}}
		if got := Classify("Some Game v1.2.0", files); got != Games {
			t.Errorf(".%s: Classify = %q, want games", ext, got)
		}
	}
	mostlyNSZ := []metadata.File{{Path: "Base.nsz", Size: 8 << 30}, {Path: "Update.nsz", Size: 1 << 30}, {Path: "cover.jpg", Size: 1 << 20}}
	if got := Classify("Some Game + Update", mostlyNSZ); got != Games {
		t.Errorf("mostly .nsz: %q", got)
	}
	// .iso and .pkg count as games only with a platform tag.
	for _, c := range []struct {
		name, file, want string
	}{
		{"Some Game (PS4) [CUSA12345]", "game.pkg", Games},
		{"Some.Game.PS5-DUPLEX", "game.pkg", Games},
		{"Some Game [PS2] (USA)", "game.iso", Games},
		{"Some Game WiiU", "game.iso", Games},
		{"Some Game XBOX360 PAL", "game.iso", Games},
		{"Some Tool for macOS", "installer.pkg", Software},
		{"debian-13.1.0-amd64-netinst", "debian.iso", Software},
	} {
		if got := Classify(c.name, []metadata.File{{Path: c.file, Size: 4 << 30}}); got != c.want {
			t.Errorf("Classify(%q, %s) = %q, want %q", c.name, c.file, got, c.want)
		}
	}
}
