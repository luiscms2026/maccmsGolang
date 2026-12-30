package taxonomy

import (
	_ "embed"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed pinyin.dat
var pinyinData string

// pinyinOnce guards the lazy build of the char -> syllable table.
var pinyinOnce sync.Once
var pinyinTable map[rune]string

// PinyinTable returns the char -> pinyin-syllable table parsed from the v11
// resources/pinyin/pinyin.dat resource (each `syllable:a,b,c|…` group maps every
// listed rune to its syllable). It is lazily built once and shared. A parse
// failure yields an empty table (Pinyin then drops non-ASCII runes, as before).
func PinyinTable() map[rune]string {
	pinyinOnce.Do(func() {
		pinyinTable = parsePinyin(pinyinData)
	})
	return pinyinTable
}

// parsePinyin parses the v11 pinyin.dat text: `syllable:char,char,…|…`.
func parsePinyin(data string) map[rune]string {
	table := make(map[rune]string)
	for _, group := range strings.Split(data, "|") {
		colon := strings.IndexByte(group, ':')
		if colon < 0 {
			continue
		}
		syl := group[:colon]
		for _, r := range group[colon+1:] {
			if r == ',' {
				continue
			}
			table[r] = syl
		}
	}
	return table
}

func Initial(en string) string {
	first, _ := utf8.DecodeRuneInString(en)
	upper := unicode.ToUpper(first)
	if (upper >= 'A' && upper <= 'Z') || (upper >= '0' && upper <= '9') {
		return string(upper)
	}
	return ""
}

func DefaultPinyin(name string, maxLen int) string {
	return Pinyin(name, PinyinTable(), maxLen)
}

// Pinyin mirrors v10 Pinyin::get(text, maxLen) with retFormat "all"
// (app/common/util/Pinyin.php:get). It walks the trimmed text rune by rune:
//
//   - ASCII letters and digits are kept verbatim (spaces are kept here and then
//     dropped by the separator-removal pass below, matching v10);
//   - other single-byte ASCII symbols are dropped;
//   - non-ASCII runes are replaced by their table value when present and
//     dropped otherwise (so "Café" becomes "Caf" with an empty table).
//
// The v10 separator set is then removed and the result truncated to maxLen
// runes (matching mb_substr). The result may be empty (for example a name made
// of pure symbols); handling an empty result is the caller's decision.
//
// table maps a rune to its pinyin syllable(s) (for example '动' -> "dong"); it
// is nil-safe.
func Pinyin(text string, table map[rune]string, maxLen int) string {
	var out []rune
	for _, r := range strings.Trim(text, phpTrimChars) {
		if r < utf8.RuneSelf { // single-byte ASCII
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' {
				out = append(out, r)
			}
			continue
		}
		if p, ok := table[r]; ok {
			out = append(out, []rune(p)...)
		}
	}

	s := string(out)
	s = strings.NewReplacer(
		" ", "", "+", "", "/", "", "\\", "", "|", "", "'", "",
		"?", "", "%", "", "#", "", "&", "", "=", "", "!", "",
		"(", "", ")", "", ";", "", ":", "", "<", "", ">", "",
	).Replace(s)

	if maxLen > 0 && utf8.RuneCountInString(s) > maxLen {
		s = string([]rune(s)[:maxLen])
	}
	return s
}
