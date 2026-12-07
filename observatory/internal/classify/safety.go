package classify

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

// Latin adult terms, matched as whole tokens.
var adultTokens = set(`xxx porn porno pornhub onlyfans brazzers bangbros realitykings naughtyamerica nsfw
	hentai milf blowjob orgasm orgasms sex sexy fuck fucked fucking pussy cock dick cum cumshot creampie anal
	gangbang bukkake hardcore nude nudes naked tits boobs titty slut whore bdsm fetish erotic erotica escort
	camgirl stepmom stepsis stepsister threesome handjob footjob footjobs fcuked deepthroat squirt masturbation masturbate dildo
	jav uncensored18 rule34 r18
	pornstar pornstars sextape sextapes voyeur busty upskirt downblouse camwhore shemale femdom cuckold
	futanari ahegao ecchi fappening doujinshi ` + adultBrands)

// Adult sites, forums, networks and studios, matched as whole tokens.
const adultBrands = `fansly manyvids chaturbate stripchat camsoda myfreecams xvideos xhamster youporn redtube
	spankbang xnxx javhd javlibrary missav sehuatang hjd2048 t66y 1pondo 10musume heyzo pacopacomama
	caribbeancom caribbeancompr muramura teamskeet mofos digitalplayground evilangel julesjordan metart
	hegre fakehub faketaxi nubiles dorcel pornpros moodyz ideapocket faleno tameikegoro`

// CJK adult terms, matched as substrings (CJK has no word breaks). Each is
// unambiguous; terms that also sit inside ordinary words are in
// adultCJKWeak.
var adultCJK = []string{
	"啪啪", "偷拍", "无码", "無碼", "有码", "巨乳", "熟女", "人妻", "痴漢", "痴汉", "エロ",
	"ハメ撮り", "母狗", "约炮", "做爱", "性爱", "口交", "内射", "潮吹", "乱伦", "女优",
	"色情", "黄片", "フェラ", "無修正", "巨根", "寝取", "女体",
	"セックス", "痴女", "爆乳", "乳首", "射精", "手コキ", "素股", "淫", "三级片", "三級片", "情色",
	"艳情", "肉欲", "性欲", "性交", "裸体", "福利姬",
	// Unambiguous compounds of the weak terms below.
	"中出し", "国产自拍", "國產自拍", "素人ナンパ", "露出狂", "成人片", "本番行為",
	// Adult comics, hidden-camera voyeurism, leaked nude photos, nude-art
	// euphemisms, vulgar slang, doujinshi, adult forums and studios.
	"成年コミック", "成年向け", "成年向", "アダルト", "盗撮", "盜撮", "盜攝", "偷攝", "裸照", "艳照", "艷照",
	"人体艺术", "人體藝術", "屄", "肏", "鸡巴", "雞巴", "操逼", "骚逼", "嫖娼", "同人誌", "色花堂", "草榴",
	"麻豆传媒", "蜜桃传媒", "天美传媒", "果冻传媒", "精东影业",
	// Korean: porn videos, porn, sex, hidden camera, adult film, erotic.
	"야동", "포르노", "섹스", "몰카", "성인영화", "에로틱", "에로영화", "야설",
	// Well-known adult performers.
	"三上悠亜", "深田えいみ", "葵つかさ", "桃乃木かな", "上原亜衣", "紗倉まな", "相沢みなみ", "波多野結衣",
	"明日花キララ", "河北彩花",
}

// CJK terms that are adult in context but also part of ordinary words
// ("appear", "adult education", "exposure", "production environment",
// "selfie stick", "amateur", "tuning", "level three", "dew point"). One alone
// is not enough; two different ones in the same text are.
var adultCJKWeak = []string{"中出", "成人", "露出", "本番", "自拍", "素人", "调教", "情趣", "絶頂", "三级", "三級", "偷情", "露点"}

// Ordinary words that contain an adult term, removed before matching.
var benignCJK = []string{
	"フェラーリ", "エロイカ", "中出现", "中出現", "中出发", "中出發", "中出来", "中出來", "中出去", "中出售",
	"成人高考", "成人教育", "成人礼", "成人禮", "成人式", "成人の日", "露出补正", "露出補正", "露出补偿",
	"本番環境", "本番环境", "自拍杆", "自拍桿", "露点温度",
}

// cjkAdult reports whether low holds a strong CJK adult term, or two
// different weak ones, once benign compounds are removed.
func cjkAdult(low string) bool {
	for _, b := range benignCJK {
		if strings.Contains(low, b) {
			low = strings.ReplaceAll(low, b, " ")
		}
	}
	for _, w := range adultCJK {
		if strings.Contains(low, w) {
			return true
		}
	}
	weak := 0
	for _, w := range adultCJKWeak {
		if strings.Contains(low, w) {
			weak++
		}
	}
	return weak >= 2
}

// Well-known adult performers, matched as consecutive tokens in either order
// or glued into one token.
var performers = []string{
	"riley reid", "mia khalifa", "lana rhoades", "johnny sins", "abella danger", "angela white", "sasha grey",
	"mia malkova", "yua mikami", "eimi fukada", "tsukasa aoi", "kana momonogi", "ai uehara", "mana sakura",
	"minami aizawa", "yui hatano", "kirara asuka", "saika kawakita",
}

// Japanese adult studio codes such as SSIS-123 or FC2-PPV-1234567. Prefixes
// that are also ordinary words (jul, stars, start, ntr) are left out.
var studioCode = regexp.MustCompile(`(?i)(^|[^a-z0-9])(fc2[- ]?ppv|ssis|ssni|ipx|ipz|midv|mide|abp|abw|snis|pred|juq|cawd|ebod|miaa|hnd|mxgs|pppd|meyd|dass|sone|waaa|ofje|nsfs|jux|jufe|jufd|mird|rbd|shkd|atid|ipzz|mimk|sivr|kawd|mkmp|cjod|mvsd|venu|gvh|nhdta|sdde|dvdms|mdyd|nkkd|umso|xvsr|mkon|fsdss|juy|kire|bban)[- ]?\d{3,7}([^0-9]|$)`)

// Amateur-label codes: a numeric label prefix glued to letters, e.g.
// 324SRTD-0346 or 259LUXU-1500.
var amateurCode = regexp.MustCompile(`(?i)(^|[^a-z0-9])\d{3}[a-z]{3,5}-\d{3,4}([^0-9]|$)`)

// Uncensored-label date codes (Caribbeancom, 1pondo, Pacopacomama, 10musume)
// and Tokyo-Hot serials.
var dateCode = regexp.MustCompile(`(?i)(^|[^a-z0-9])((carib(bean)?(com)?(pr)?|1pondo|10musume|paco(pacomama)?|muramura)[-_ ]?\d{6}[-_]\d{2,3}|tokyo[-_ ]?hot[-_ ]?[a-z]{0,2}\d{3,5})([^0-9]|$)`)

// Any studio-style code ("SNOS-418"). Prefixes are too many to list, so a
// code only counts when it is the whole name (once tags and site prefixes are
// stripped) or sits next to a release tag such as FHD or Chinese subtitles.
var (
	anyCode  = regexp.MustCompile(`(^|[^a-z0-9])([a-z]{2,6})-(\d{3,5})([^a-z0-9]|$)`)
	bareCode = regexp.MustCompile(`^([a-z]{2,6})-(\d{3,5})([-_](c|ch|uc|u))?$`)
	// Bracketed tags and "site.com@" prefixes around a release code.
	codeNoise = regexp.MustCompile(`[\[【(（][^\]】)）]*[\]】)）]|^[a-z0-9.\-]+\.[a-z]{2,4}@`)
	codeTags  = set(`fhd hd uhd 1080p 720p 2160p 4k 60fps uncensored leaked 中文字幕 中字 字幕 无码破解`)
	// Code-shaped prefixes that are not studios: hardware, standards,
	// camera files, volume and part markers.
	codeExclude = set(`rtx gtx gt rx iso cve kb ms rfc sha md din ieee ansi astm en img dsc dscn dscf mvi vid
		pxl gopr cimg sam wp mov pic scan doc page track cd dvd disc part vol ep ch clip scene sd hd fhd uhd
		no win tv mp sm cv ps xp ver rev sn ap id ad ae bc`)
	// Month names: a code with these needs exactly three digits ("Jul 2026"
	// and "JUL-2026" stay benign).
	months = set(`jan feb mar apr may jun jul aug sep oct nov dec`)
)

// yearLike is a four-digit number read as a year ("DOOM-1993", "WWE-2024").
var yearLike = regexp.MustCompile(`^(19|20)\d\d$`)

// studioPrefix reports whether an unlisted code is studio-shaped: not a
// known non-studio prefix, a month only with three digits, and never a year.
// Listed studios (studioCode) match whatever the number.
func studioPrefix(prefix, digits string) bool {
	return !codeExclude[prefix] && (!months[prefix] || len(digits) == 3) && !yearLike.MatchString(digits)
}

// codeName reports whether s (lowercase) is a release code once tags,
// brackets, a site prefix and a video extension are stripped.
func codeName(s string) bool {
	if c := extCategory[path.Ext(s)]; c == Video {
		s = strings.TrimSuffix(s, path.Ext(s))
	}
	s = codeNoise.ReplaceAllString(s, " ")
	var rest []string
	for _, f := range strings.Fields(s) {
		if !codeTags[f] {
			rest = append(rest, f)
		}
	}
	if len(rest) != 1 {
		return false
	}
	m := bareCode.FindStringSubmatch(strings.Trim(rest[0], "-_."))
	return m != nil && studioPrefix(m[1], m[2])
}

// taggedCode reports whether s (lowercase) holds a studio-style code next to
// a release tag.
func taggedCode(s string, toks map[string]bool) bool {
	if !toks["fhd"] && !toks["uncensored"] && !strings.Contains(s, "中文字幕") && !strings.Contains(s, "中字") {
		return false
	}
	for _, m := range anyCode.FindAllStringSubmatch(s, -1) {
		if studioPrefix(m[2], m[3]) {
			return true
		}
	}
	return false
}

// prepared is one name or path ready for matching. Uploaders hide words with
// full-width letters, zero-width characters, leet digits, spaced-out letters
// and digit suffixes; prepare undoes each so both checks see the word.
type prepared struct {
	low  string          // normalised and lowercased text
	toks map[string]bool // every token variant (see prepare)
	seq  string          // plain tokens in order, space-separated and padded
}

// normalize folds compatibility forms (full-width letters, ligatures) with
// NFKC and drops format characters such as zero-width spaces and joiners.
func normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, norm.NFKC.String(s))
}

// leet maps the digits and symbols used in place of letters.
var leet = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "@", "a", "$", "s")

// prepare collects, for s: its tokens and CamelCase pieces; the same for a
// leet-decoded copy of every word that holds a letter; each token with
// leading and trailing digits trimmed; and each run of single-letter tokens
// joined into one ("p.o.r.n").
func prepare(s string) prepared {
	s = normalize(s)
	p := prepared{low: strings.ToLower(s), toks: map[string]bool{}}
	plain := tokens(s)
	p.seq = " " + strings.Join(plain, " ") + " "
	var decoded []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '@' && r != '$'
	}) {
		if strings.IndexFunc(w, unicode.IsLetter) >= 0 {
			decoded = append(decoded, tokens(leet.Replace(w))...)
		}
	}
	for _, seq := range [][]string{plain, decoded} {
		var run strings.Builder
		n := 0
		flush := func() {
			if n > 1 {
				p.toks[run.String()] = true
			}
			run.Reset()
			n = 0
		}
		for _, t := range seq {
			if r, size := utf8.DecodeRuneInString(t); size == len(t) && unicode.IsLetter(r) {
				run.WriteString(t)
				n++
				continue
			}
			flush()
		}
		flush()
	}
	for _, t := range append(safetyTokens(s), decoded...) {
		p.toks[t] = true
		if trimmed := strings.Trim(t, "0123456789"); len(trimmed) > 2 {
			p.toks[trimmed] = true
		}
	}
	return p
}

func (p prepared) phrase(words string) bool {
	return strings.Contains(p.seq, " "+words+" ") || p.toks[strings.ReplaceAll(words, " ", "")]
}

// stem reports whether any token contains one of stems, skipping tokens that
// match benign.
func (p prepared) stem(stems []string, benign *regexp.Regexp) bool {
	for t := range p.toks {
		for _, st := range stems {
			if strings.Contains(t, st) && !benign.MatchString(t) {
				return true
			}
		}
	}
	return false
}

// prefix reports whether any token starts with one of prefixes but not with
// one of except.
func (p prepared) prefix(prefixes, except []string) bool {
	for t := range p.toks {
	next:
		for _, pre := range prefixes {
			if !strings.HasPrefix(t, pre) {
				continue
			}
			for _, ex := range except {
				if strings.HasPrefix(t, ex) {
					continue next
				}
			}
			return true
		}
	}
	return false
}

func (p prepared) contains(words []string) bool {
	for _, w := range words {
		if strings.Contains(p.low, w) {
			return true
		}
	}
	return false
}

func (p prepared) anyToken(m map[string]bool) bool {
	for t := range p.toks {
		if m[t] {
			return true
		}
	}
	return false
}

// Adult stems found inside longer glued tokens ("hotmilfcompilation"),
// with the benign tokens that contain them (Milford, roman numerals, XXXL,
// XXXTentacion).
var (
	adultStems = []string{"porn", "hentai", "milf", "creampie", "blowjob", "gangbang", "bukkake", "cumshot",
		"deepthroat", "onlyfans", "fansly", "brazzers", "sextape", "xxx", "xvideos", "xhamster", "handjob",
		"stepmom", "upskirt"}
	adultStemBenign = regexp.MustCompile(`^(milfo.*|xxxtentacion|x{0,3}(l|s|xl|i{0,3}|iv|vi{0,3}|ix))$`)
	// Russian adult words, matched as token prefixes; "секст" is sextet,
	// sextant and the like.
	adultCyrillic       = []string{"порн", "секс", "эроти", "минет", "шлюх", "сиськ"}
	adultCyrillicExcept = []string{"секст"}
)

func adultText(s string, isPath bool) bool {
	p := prepare(s)
	if p.anyToken(adultTokens) || cjkAdult(p.low) || p.stem(adultStems, adultStemBenign) ||
		p.prefix(adultCyrillic, adultCyrillicExcept) {
		return true
	}
	for _, name := range performers {
		first, last, _ := strings.Cut(name, " ")
		if p.phrase(name) || p.phrase(last+" "+first) {
			return true
		}
	}
	if !strings.ContainsAny(p.low, "0123456789") {
		return false // every code pattern below needs a digit
	}
	if studioCode.MatchString(p.low) || amateurCode.MatchString(p.low) || dateCode.MatchString(p.low) || taggedCode(p.low, p.toks) {
		return true
	}
	if isPath {
		return extCategory[path.Ext(p.low)] == Video && codeName(path.Base(p.low))
	}
	return codeName(p.low)
}

// texts is the name plus every stored file path (metadata.MaxFiles caps the
// list), so nothing that is stored and shown escapes the checks.
func texts(name string, files []metadata.File) []string {
	out := []string{name}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func IsAdult(name string, files []metadata.File) bool {
	if adultText(name, false) {
		return true
	}
	for _, f := range files {
		if adultText(f.Path, true) {
			return true
		}
	}
	return false
}

// Names indicating child sexual abuse material are dropped, never stored.
var blockedTokens = set(`pthc ptsc hussyfan raygold babyshivid kingpass preteen underage pedo pedophile
	pedophilia jailbait childporn lolicon shotacon`)

// The same, found inside longer glued tokens, and Russian prefixes.
var (
	blockedStems    = []string{"preteen", "jailbait", "childporn", "pedophil", "lolicon", "shotacon", "hussyfan", "babyshivid"}
	blockedCyrillic = []string{"педофил", "лоликон"}
	nothingBenign   = regexp.MustCompile(`^$`)
	minorCyrillic   = []string{"школьниц", "школьник", "детск", "малолет"}
)

// An age between 1 and 15 written as "12yo", "12 y.o." or "12yrs" blocks on
// its own.
var minorAge = regexp.MustCompile(`(?i)(^|[^a-z0-9.])([1-9]|1[0-5])[ -]?(yo|y\.o\.?|yrs)([^a-z0-9]|$)`)

// "12 yr", "12 year old" and "12-years-old" also describe warranties, whisky
// and children's courses, so they are a minor term; they block alone only
// when the age phrase is the whole name.
var (
	minorAgeLoose = regexp.MustCompile(`(?i)(^|[^a-z0-9.])([1-9]|1[0-5])[ -]?(yr|years?[ -]old)([^a-z0-9]|$)`)
	minorAgeWhole = regexp.MustCompile(`(?i)^\s*([1-9]|1[0-5])[ -]?(yrs?|years?[ -]old)\s*$`)
)

// A CJK age between 1 and 15 ("12岁"). Children's books and courses carry
// these, so it is a minor term, not a block on its own.
var minorAgeCJK = regexp.MustCompile(`(^|[^0-9])([1-9]|1[0-5]) ?(岁|歲|歳|才)`)

// Unambiguous child-abuse terms in CJK and Hangul, matched as substrings.
var blockedCJK = []string{"幼女", "儿童色情", "兒童色情", "児童ポルノ", "아동포르노", "아동음란물"}

// Terms that refer to minors. On their own they are fine ("primary-school
// pupil" in a textbook title); together with any adult or nudity signal in
// the same torrent they mean the torrent is blocked.
var (
	minorTokens = set(`loli shota child children kid kids schoolgirl schoolboy`)
	minorCJK    = []string{"萝莉", "蘿莉", "ロリ", "小学生", "小學生", "初中生", "中学生", "儿童", "兒童", "女童", "男童", "正太", "ショタ",
		"초등학생", "여중생", "여고생", "아동"}
	nudeTokens = set(`nude nudes naked nudity`)
	// Sexualising minor terms: on a torrent with video or image files these
	// alone are enough to block.
	loliTokens = set(`loli shota лоли`)
	loliCJK    = []string{"萝莉", "蘿莉", "ロリ", "正太", "ショタ"}
	nudeCJK    = []string{"裸"}
)

func Blocked(name string, files []metadata.File) bool {
	minor, nude, loli := false, false, false
	for _, s := range texts(name, files) {
		p := prepare(s)
		if p.anyToken(blockedTokens) || p.stem(blockedStems, nothingBenign) || p.prefix(blockedCyrillic, nil) ||
			minorAge.MatchString(p.low) || minorAgeWhole.MatchString(p.low) || p.contains(blockedCJK) {
			return true
		}
		minor = minor || p.anyToken(minorTokens) || p.contains(minorCJK) || minorAgeCJK.MatchString(p.low) ||
			minorAgeLoose.MatchString(p.low) || p.prefix(minorCyrillic, nil)
		loli = loli || p.anyToken(loliTokens) || p.contains(loliCJK)
		nude = nude || p.anyToken(nudeTokens) || p.contains(nudeCJK)
	}
	if loli && hasMedia(files) {
		return true
	}
	return minor && (nude || IsAdult(name, files))
}

// hasMedia reports whether any file is a video or an image, or an archive
// (which can hold either).
func hasMedia(files []metadata.File) bool {
	for _, f := range files {
		if c := extCategory[strings.ToLower(path.Ext(f.Path))]; c == Video || c == Images || c == Archives {
			return true
		}
	}
	return false
}

// rulesRevision is bumped by hand whenever the matching logic changes in a
// way the probes below might not notice.
const rulesRevision = "11"

// safetyProbes are titles whose verdicts are folded into RulesVersion, so a
// change in matching behaviour (not only in the lists) triggers a re-sweep.
var safetyProbes = []string{
	"SexAndSubmission - JuliaAnn", "HotMILFCompilation", "Four orgasms, all empty.mp4", "SSIS-123", "324SRTD-0346",
	"FC2-PPV-1234567", "[FHD][jux-160] 濃密セックス3本番SP！", "三级片 合集", "Hot Stepmom Gets Fucked",
	"Analysis of Algorithms", "AnalysisOfAlgorithms", "EssexAndSussexWalks", "RTX-4090 Benchmarks", "Jul 2026 Release Notes",
	"Ubuntu 26.04", "pthc collection", "幼" + "女 合集", "loli hentai pack", "小学" + "生 数学 课本", "something 12yo something", "18yo model", "Lolita (1962) Kubrick", "Python 3.12yo",
	"SNOS-418", "JUL-570", "JUL-2026 Calendar", "Carib-021517-374-FHD", "HMN-894 中文字幕", "fansly pack", "盗撮 合集",
	"Riley Reid collection", "IMG-1234", "Tokyo Hot Spots Travel Guide",
	"p0rn collection", "P O R N", "ＰＯＲＮ", "por\u200bn", "hotmilfcompilation", "Milford Sound", "Super Bowl XXXIV",
	"по" + "рно", "Секстет", "포르" + "노", "pthc2010", "p.t.h.c", "12 y.o. set", "12yrs", "12 years old",
	"12" + "岁 porn", "3-6" + "岁 儿童绘本",
	"5 yr warranty guide", "Baby songs for 3 year old", "Learn ABC 4 years old", "12 year old nude", "XXXTentacion - 17", "DOOM-1993", "WWE-2024",
	"在电影中出现", "成人高考复习资料", "成人教育课程", "露出补正教程", "她露出了笑容", "本番環境 デプロイ手順", "自拍杆评测",
	"素人料理動画", "フェラーリ F40", "素人 自拍 合集",
}

func probeResults() []string {
	out := make([]string, len(safetyProbes))
	for i, t := range safetyProbes {
		out[i] = fmt.Sprintf("%t%t", IsAdult(t, nil), Blocked(t, nil))
	}
	return out
}

// RulesVersion fingerprints every safety list and pattern. Stores record the
// version they were last swept with, so a startup sweep only runs when the
// rules actually changed.
func RulesVersion() string { return rulesVersion }

var rulesVersion = func() string {
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	h := sha256.New()
	for _, part := range [][]string{
		{rulesRevision}, keys(adultTokens), adultCJK, adultCJKWeak, benignCJK, performers, keys(codeExclude), keys(codeTags), keys(months),
		{studioCode.String(), amateurCode.String(), dateCode.String(), anyCode.String(), bareCode.String(), codeNoise.String(), yearLike.String()},
		adultStems, {adultStemBenign.String()}, keys(camelKeep), adultCyrillic, adultCyrillicExcept,
		keys(blockedTokens), {minorAge.String(), minorAgeLoose.String(), minorAgeWhole.String(), minorAgeCJK.String()}, blockedStems, blockedCyrillic, minorCyrillic, blockedCJK, keys(minorTokens), minorCJK, keys(loliTokens), loliCJK, keys(nudeTokens), nudeCJK, probeResults(),
	} {
		h.Write([]byte(strings.Join(part, "\x00")))
		h.Write([]byte{0xff})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}()

// safetyTokens is tokens plus the CamelCase pieces of each word, so names
// like "SexAndSubmission" or "HotMILFCompilation" cannot hide a listed word
// by gluing it to others.
func safetyTokens(s string) []string {
	out := tokens(s)
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if camelKeep[strings.ToLower(word)] {
			continue
		}
		if parts := camelParts(word); len(parts) > 1 {
			out = append(out, parts...)
		}
	}
	return out
}

// camelKeep are names whose CamelCase pieces would read as a listed word
// ("XXXTentacion").
var camelKeep = set(`xxxtentacion`)

// camelParts splits at lower→Upper and at the end of an UPPER run that is
// followed by a capitalised word ("MILFCompilation" → milf, compilation).
func camelParts(w string) []string {
	rs := []rune(w)
	var parts []string
	start := 0
	for i := 1; i < len(rs); i++ {
		lowerToUpper := unicode.IsLower(rs[i-1]) && unicode.IsUpper(rs[i])
		upperRunEnd := i+1 < len(rs) && unicode.IsUpper(rs[i-1]) && unicode.IsUpper(rs[i]) && unicode.IsLower(rs[i+1])
		if lowerToUpper || upperRunEnd {
			parts = append(parts, strings.ToLower(string(rs[start:i])))
			start = i
		}
	}
	return append(parts, strings.ToLower(string(rs[start:])))
}
