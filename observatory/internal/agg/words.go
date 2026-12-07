package agg

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`the and for with from you your are not but all any can her his its our out
		this that what when who will into over under about after before than then them they there these those
		1080p 720p 480p 2160p 4k x264 x265 h264 h265 hevc avc web webrip webdl dl bluray brrip bdrip hdrip dvdrip
		hdtv hdr uhd sdr aac ac3 eac3 ddp dts atmos truehd flac mp3 mkv mp4 avi rip repack proper complete season
		episode eng english multi sub subs dual audio 10bit 8bit amzn nf dsnp hmax atvp yts rarbg eztv tgx torrent
		www com org net part vol edition remastered extended version x64 x86 win windows linux mac macos android
		iso zip rar exe pack collection new full
		eztvx eztv uindex dlrip webdl remux bdremux xvid divx hdtvrip tvrip camrip hdcam telesync internal limited
		unrated dubbed subbed rus ukr ita fre ger spa jpn kor chi esp lat tgx psa yify galaxyrg rartv ettv qxr ntb
		flux edith megusta playweb kogi successfulcrab torrentgalaxy rutracker nnmclub kinozal`) {
		m[w] = true
	}
	return m
}()

func nameTokens(name string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(tok)) < 3 || stopWords[tok] {
			continue
		}
		if strings.IndexFunc(tok, unicode.IsDigit) >= 0 {
			continue // numbers, resolutions, codecs, episode tags
		}
		out[tok] = true
	}
	return out
}

// Trending ranks tokens by how much more often they appear in names first seen
// within recent than across the whole 48 h window. A token needs at least 5
// recent torrents.
func Trending(rows []store.NameRow, now time.Time, recent time.Duration, n int) []wire.Bucket {
	recentCut := now.Add(-recent)
	rc, bc := map[string]int64{}, map[string]int64{}
	for _, r := range rows {
		isRecent := !r.FirstSeen.Before(recentCut)
		for tok := range nameTokens(r.Name) {
			bc[tok]++
			if isRecent {
				rc[tok]++
			}
		}
	}
	window := 48.0
	rh := recent.Hours()
	type scored struct {
		tok   string
		r     int64
		score float64
	}
	var all []scored
	for tok, r := range rc {
		if r < 5 {
			continue
		}
		recentRate := float64(r) / rh
		baseRate := float64(bc[tok]-r+1) / (window - rh)
		all = append(all, scored{tok, r, recentRate / baseRate})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].tok < all[j].tok
	})
	if len(all) > n {
		all = all[:n]
	}
	out := make([]wire.Bucket, len(all))
	for i, s := range all {
		out[i] = wire.Bucket{Key: s.tok, Count: s.r}
	}
	return out
}
