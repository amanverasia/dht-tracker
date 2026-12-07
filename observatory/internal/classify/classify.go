// Package classify assigns a coarse content category to a torrent from its
// name and file extensions.
package classify

import (
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

const (
	Video    = "video"
	Audio    = "audio"
	Software = "software"
	Games    = "games"
	Books    = "books"
	Images   = "images"
	Archives = "archives"
	Adult    = "adult"
	Other    = "other"
)

var extCategory = map[string]string{}

func init() {
	for cat, exts := range map[string]string{
		Video:    "mkv mp4 avi mov wmv m4v ts m2ts webm mpg mpeg flv vob rmvb 3gp",
		Audio:    "mp3 flac m4a aac ogg opus wav ape alac wma dsf dff aiff",
		Software: "exe msi dmg apk deb rpm appimage iso pkg msix",
		// Console images and packages: Switch, 3DS, Wii.
		Games:    "nsp nsz xci xcz 3ds cia wbfs",
		Books:    "epub pdf mobi azw azw3 cbz cbr djvu fb2",
		Images:   "jpg jpeg png gif webp bmp tif tiff heic raw",
		Archives: "zip rar 7z tar gz bz2 xz zst",
	} {
		for _, e := range strings.Fields(exts) {
			extCategory["."+e] = cat
		}
	}
	for _, e := range strings.Fields("nfo txt srt sub idx ass ssa vtt url sfv md5 sha1 sha256 log cue torrent") {
		extCategory["."+e] = "" // sidecar files: ignored
	}
}

var (
	gameMarkers = set("fitgirl dodi elamigos gog codex tenoke skidrow plaza empress flt razor1911 cpy")
	// platformTags mark .iso and .pkg images as console games; on their own
	// those extensions are usually software. "switch" is too common a word.
	platformTags = set("ps2 ps3 ps4 ps5 psp psvita vita wii wiiu xbox xbox360 nsw gamecube ngc")
	// consoleImages are the software extensions platformTags can turn into games.
	consoleImages = set(".iso .pkg")
	order         = []string{Video, Audio, Software, Games, Books, Images, Archives, Other}
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

func tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func Classify(name string, files []metadata.File) string {
	if IsAdult(name, files) {
		return Adult
	}
	toks := tokens(name)
	bytesBy := map[string]int64{}
	var imageBytes int64 // .iso and .pkg
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f.Path))
		cat, known := extCategory[ext]
		switch {
		case !known:
			cat = Other
		case cat == "":
			continue
		}
		bytesBy[cat] += f.Size
		if consoleImages[ext] {
			imageBytes += f.Size
		}
	}
	best, bestN := Other, int64(-1)
	for _, cat := range order {
		if n, ok := bytesBy[cat]; ok && n > bestN {
			best, bestN = cat, n
		}
	}
	if best == Software || best == Archives || best == Other {
		for _, t := range toks {
			if gameMarkers[t] {
				return Games
			}
		}
	}
	if best == Software && 2*imageBytes > bytesBy[Software] {
		for _, t := range toks {
			if platformTags[t] {
				return Games
			}
		}
	}
	return best
}

// DominantExt returns the extension (lowercase, no dot) holding the most
// bytes, ignoring sidecar files, or "" if there is none.
func DominantExt(files []metadata.File) string {
	bytesBy := map[string]int64{}
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f.Path))
		if len(ext) < 2 || len(ext) > 11 {
			continue
		}
		if cat, known := extCategory[ext]; known && cat == "" {
			continue
		}
		bytesBy[ext[1:]] += f.Size
	}
	keys := make([]string, 0, len(bytesBy))
	for k := range bytesBy {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	best, bestN := "", int64(-1)
	for _, k := range keys {
		if bytesBy[k] > bestN {
			best, bestN = k, bytesBy[k]
		}
	}
	return best
}
