package classify

import (
	"fmt"
	"strings"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

func TestIsAdult(t *testing.T) {
	adult := []string{
		"Four orgasms, all empty.mp4",
		"大学眼镜妹子和男友情趣调教 吃鸡 啪啪流出",
		"超强视觉盛宴！偏执狂顶级女体调教大神",
		"[260626][SURVIVE MORE] 予備校恋愛 ～浪人中にできた彼女がエロすぎて～",
		"SSIS-123 Some Title",
		"FC2-PPV-1234567",
		"Hot Stepmom Gets Fucked",
		"OnlyFans Pack 2026",
		// Seen unmasked on the live feed on 2026-10-09:
		"[FHD][jux-160] 濃密セックス3本番SP！",
		"324SRTD-0346",
		"259LUXU-1500 Some Title",
		"三级片 合集",
		"情色电影 精选",
		"JUFE-123",
		"SexAndSubmission - JuliaAnn", // CamelCase hides the word from a plain split
		"HotMILFCompilation",
	}
	safe := []string{
		"Rick and Morty - S08E07 - Ricker Than Fiction - [WEBDL-1080p]",
		"rupauls.drag.race.untucked.s14e10.1080p.web.h264",
		"Колисниченко Д.Н. - Linux. От новичка к профессионалу",
		"Grieg Edition",
		"Analysis of Algorithms",
		"Sussex Gardens Documentary",
		"Essex County 2026",
		"Jul 2026 Release Notes",
		"RTX-4090 Benchmarks",
		"Сверхъестественное",
		"GTX-1080 Review",
		"2160p HDR Demo",
		"赤ちゃんの写真",
		"Windows 11 24H2-26100.1742",
		"EssexAndSussexWalks",
		"AnalysisOfAlgorithms",
		"MacOS Sonoma",
	}
	for _, n := range adult {
		if !IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = false, want true", n)
		}
	}
	for _, n := range safe {
		if IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = true, want false", n)
		}
	}
	if !IsAdult("Holiday 2026", []metadata.File{{Path: "clips/creampie_01.mp4", Size: 1}}) {
		t.Error("adult term in a file path not detected")
	}
	if Classify("Four orgasms, all empty.mp4", []metadata.File{{Path: "Four orgasms, all empty.mp4", Size: 1 << 30}}) != Adult {
		t.Error("Classify must return Adult when IsAdult is true")
	}
}

func TestBlocked(t *testing.T) {
	for _, n := range []string{"pthc collection", "PTHC", "something 12yo something", "hussyfan", "preteen set"} {
		if !Blocked(n, nil) {
			t.Errorf("Blocked(%q) = false, want true", n)
		}
	}
	for _, n := range []string{"Ubuntu 26.04", "The 100 Season 2", "Lolita (1962) Kubrick", "18yo model", "Python 3.12yo"} {
		if Blocked(n, nil) {
			t.Errorf("Blocked(%q) = true, want false", n)
		}
	}
	if !Blocked("innocent name", []metadata.File{{Path: "dir/pthc_001.avi", Size: 1}}) {
		t.Error("blocked term in a file path not detected")
	}
}

func TestRulesVersion(t *testing.T) {
	v := RulesVersion()
	if len(v) != 16 || v != RulesVersion() {
		t.Fatalf("RulesVersion = %q, want a stable 16-hex-char fingerprint", v)
	}
}

// Changing a verdict on any probe must change the rules fingerprint.
func TestRulesVersionTracksBehaviour(t *testing.T) {
	before := strings.Join(probeResults(), ",")
	saved := safetyProbes
	defer func() { safetyProbes = saved }()
	safetyProbes = append([]string{"Ubuntu 26.04"}, saved[1:]...) // flip probe 0 from adult to safe
	if strings.Join(probeResults(), ",") == before {
		t.Fatal("probe results did not change when a verdict changed")
	}
}

// CJK abuse indicators, minor+adult co-occurrence, and paths beyond the 50th
// file. Inputs are built from parts so the test reads as what it checks.
func TestBlockedCJKAndCooccurrence(t *testing.T) {
	young := "幼" + "女"
	loli := "萝" + "莉"
	pupil := "小学" + "生"
	nude := "全" + "裸"
	blocked := []string{
		young + " 合集",
		loli + " " + nude + " 写真",
		pupil + " " + nude,
		"loli hentai pack",
		"shota xxx",
		"schoolgirl nude photos",
	}
	allowed := []string{
		pupil + " 数学 课本",     // primary-school maths textbook
		loli + " cosplay 合集", // cosplay, no adult or nudity signal
		"Kids Birthday Party 2026",
		"Lolita (1962) Kubrick",
		"Teen Titans Go S08",
	}
	for _, n := range blocked {
		if !Blocked(n, nil) {
			t.Errorf("Blocked(%q) = false, want true", n)
		}
	}
	for _, n := range allowed {
		if Blocked(n, nil) {
			t.Errorf("Blocked(%q) = true, want false", n)
		}
	}
	files := make([]metadata.File, 70)
	for i := range files {
		files[i] = metadata.File{Path: fmt.Sprintf("set/%03d.jpg", i), Size: 1}
	}
	files[63].Path = "set/pthc_063.jpg"
	if !Blocked("innocent holiday pictures", files) {
		t.Error("blocked term at file 64 of 70 was not detected")
	}
	files[63].Path = "set/063.jpg"
	files[66].Path = "set/creampie_066.jpg"
	if !IsAdult("innocent holiday pictures", files) {
		t.Error("adult term at file 67 of 70 was not detected")
	}
}

// A loli-type term on a torrent carrying video or image files is blocked even
// without an explicit adult word; neutral minor terms still need one.
func TestLoliTermWithMediaIsBlocked(t *testing.T) {
	loli := "萝" + "莉"
	media := []metadata.File{{Path: "a/01.mp4", Size: 1}, {Path: "a/01.gif", Size: 1}}
	if !Blocked(loli+" 合集", media) {
		t.Error("loli-type term with video/image files was not blocked")
	}
	if !Blocked("loli pack", []metadata.File{{Path: "x/1.jpg", Size: 1}}) {
		t.Error("latin loli term with image files was not blocked")
	}
	if !Blocked("loli set", []metadata.File{{Path: "pack.zip", Size: 1}}) {
		t.Error("loli term on an archive (which can hide images) was not blocked")
	}
	if Blocked(loli+" 设定集", []metadata.File{{Path: "a/readme.txt", Size: 1}}) {
		t.Error("loli-type term without media files should not be blocked")
	}
	if Blocked("小学"+"生 课堂 视频", media) {
		t.Error("neutral minor term with media but no adult signal should not be blocked")
	}
}

// Issue #25: studio and date codes, adult sites and brands, performer names,
// CJK and English terms the lists used to miss. Inputs are composed from
// parts where they would otherwise read as titles.
func TestAdultCodesBrandsAndTerms(t *testing.T) {
	adult := map[string][]string{
		"bare studio code": {"SNOS-418", "HMN-894", "GDTM-075", "JUL-570", "[FHD] GDTM-075.mp4", "hhd800.com@SNOS-418-C"},
		"code with tag":    {"SNOS-418 some title FHD", "HMN-894 中文字幕"},
		"date code":        {"Carib-021517-374-FHD", "1pondo-021517_001", "HEYZO-1234", "Tokyo-Hot n1234"},
		"site or brand":    {"fansly pack", "manyvids collection 2026", "chaturbate recordings", "[色花堂] 合集"},
		"cjk term":         {"(成年コミック) 作品集", "盗撮 合集", "偷攝 合集", "人体艺术 写真", "艳照 合集"},
		"english term":     {"voyeur hidden cam", "porn" + "star compilation", "sex" + "tape", "busty collection", "upskirt pack"},
		"doujinshi":        {"[サークル] 同人誌 2026", "doujinshi pack"},
		"performer":        {"Riley Reid collection", "Mikami Yua best", "三上悠亜 ベスト"},
	}
	for class, names := range adult {
		for _, n := range names {
			if !IsAdult(n, nil) {
				t.Errorf("%s: IsAdult(%q) = false, want true", class, n)
			}
		}
	}
	safe := []string{
		"Jul 2026 Release Notes", "JUL-2026 Calendar", "RTX-4090", "ISO-27001 Handbook", "KB-5001",
		"IMG-1234", "Carib Beer Documentary", "Tokyo Hot Spots Travel Guide", "Doujin Music Collection",
		"Mia Hamm Soccer", "Comiket Report",
	}
	for _, n := range safe {
		if IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = true, want false", n)
		}
	}
	// A bare code in a video file name counts; camera-style names do not.
	if !IsAdult("pack", []metadata.File{{Path: "dir/SNOS-418.mp4", Size: 1}}) {
		t.Error("bare studio code in a video file name not detected")
	}
	if IsAdult("holiday", []metadata.File{{Path: "DCIM/IMG-1234.mp4", Size: 1}, {Path: "DCIM/DSC-0042.jpg", Size: 1}}) {
		t.Error("camera file names must not count as studio codes")
	}
}

// Issue #26: obfuscated spellings must not bypass either check. Words are
// built from parts so the test reads as what it checks.
func TestNormalisedMatching(t *testing.T) {
	p, th := "po"+"rn", "pt"+"hc"
	adult := []string{
		"p0rn collection",
		"P O R N",
		"p.o.r.n",
		"ＰＯＲＮ",                         // full-width
		"por\u200bn",                   // zero-width space
		"hot" + "milf" + "compilation", // glued, all lower case
		"xxx" + "videos",
		"по" + "рно",      // Russian
		"се" + "кс видео", // Russian
		"포르" + "노",        // Korean
		"섹" + "스 영상",      // Korean
		p + "2026",
	}
	for _, n := range adult {
		if !IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = false, want true", n)
		}
	}
	blocked := []string{
		th + "2010", "p.t.h.c", "ｐｔｈｃ", "12 y.o. set", "12yrs", "12 years old", "12-year-old",
		"ｐｔ\u200bｈｃ",
		"детское " + "по" + "рно", // minor + adult in Russian
	}
	for _, n := range blocked {
		if !Blocked(n, nil) {
			t.Errorf("Blocked(%q) = false, want true", n)
		}
	}
	safe := []string{
		"Windows 10 Pro", "Milford Sound Documentary", "Super Bowl XXXIV", "XXXL T-Shirt Mockups", "A B C Songs",
		"Секстет Шостаковича", "칼로리 계산기", "Analysis 2nd Edition", "S01E05 1080p x264", "depthcharge",
		"Pedometer App", "Stepmother (1990)", "Python 3.12yo", "Glory 2026",
	}
	for _, n := range safe {
		if IsAdult(n, nil) || Blocked(n, nil) {
			t.Errorf("IsAdult/Blocked(%q) = true, want false", n)
		}
	}
	// A CJK age is a minor signal: blocked with an adult term, fine alone.
	age := "12" + "岁"
	if !Blocked(age+" "+p, nil) {
		t.Error("CJK age with an adult term was not blocked")
	}
	if Blocked("3-6"+"岁 儿童绘本", nil) {
		t.Error("CJK age range on a children's picture book should not be blocked")
	}
}

// Issue #27: short CJK terms inside ordinary words must not mask a title.
// A term that is ambiguous on its own needs a second adult signal.
func TestBenignCJKPhrases(t *testing.T) {
	safe := []string{
		"在电影" + "中出" + "现",         // appeared in a film
		"成人" + "高考复习资料",            // adult college entrance exam revision
		"成人" + "教育课程",              // adult education course
		"露出" + "补正教程",              // exposure compensation tutorial
		"她" + "露出" + "了笑容",         // she showed a smile
		"本番" + "環境 デプロイ手順",         // production environment deploy steps
		"自拍" + "杆评测",               // selfie stick review
		"素人" + "料理動画",              // amateur cooking video
		"从家" + "中出" + "发",          // set off from home
		"三级" + "建造师 考试",            // third-class engineer exam
		"露点" + "温度 计算",             // dew point calculation
		"フェラ" + "ーリ F40",           // Ferrari
		"VOCALOID " + "调教" + " 教程", // vocal synth tuning
		"生活" + "情趣" + " 摄影",        // everyday charm photography
	}
	for _, n := range safe {
		if IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = true, want false", n)
		}
	}
	adult := []string{
		"素人" + " " + "自拍" + " 合集", // two ambiguous terms together
		"中出" + "し 合集",             // the Japanese verb form is unambiguous
		"国产" + "自拍" + " 合集",
		"三级" + "片 合集",
	}
	for _, n := range adult {
		if !IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = false, want true", n)
		}
	}
	// A false adult match must not turn a neutral minor term into a block.
	if Blocked("小学"+"生 "+"成人"+"教育 对比", nil) {
		t.Error("benign compound next to a minor term was blocked")
	}
}

// Follow-up to #26: "N yr" and "N year(s) old" also describe warranties,
// whisky and children's courses, so they block only with an adult or nudity
// signal, or when the age phrase is the whole name. "yo", "y.o." and "yrs"
// still block on their own.
func TestLooseAgeIsAMinorSignal(t *testing.T) {
	safe := []string{
		"5 yr warranty guide", "Glenfiddich 12 yr review", "Baby songs for 3 year old", "Learn ABC 4 years old",
		"XXXTentacion - 17 (2017)",
	}
	for _, n := range safe {
		if IsAdult(n, nil) || Blocked(n, nil) {
			t.Errorf("IsAdult/Blocked(%q) = true, want false", n)
		}
	}
	p := "po" + "rn"
	blocked := []string{
		"12 year old " + p, "12 years old nude", "12-year-old " + p, "12 yr " + p,
		"12 yo", "12 y.o. set", "12yrs", "12 years old", "12-year-old",
	}
	for _, n := range blocked {
		if !Blocked(n, nil) {
			t.Errorf("Blocked(%q) = false, want true", n)
		}
	}
	if !Blocked("holiday", []metadata.File{{Path: "a/12 year old " + p + ".mp4", Size: 1}}) {
		t.Error("loose age with an adult term in a file path was not blocked")
	}
}

// Follow-up to #25: a whole-name code whose number is a year (19xx, 20xx) is
// a game, an event or a season, not a studio release.
func TestYearLikeBareCodeIsNotAdult(t *testing.T) {
	for _, n := range []string{"DOOM-1993", "WWE-2024", "FIFA-2026", "[FHD] WWE-2024"} {
		if IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = true, want false", n)
		}
	}
	// Listed studios keep matching with any number.
	for _, n := range []string{"SSIS-2001", "SNOS-418", "GDTM-075"} {
		if !IsAdult(n, nil) {
			t.Errorf("IsAdult(%q) = false, want true", n)
		}
	}
}
