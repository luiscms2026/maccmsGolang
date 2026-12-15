package taxonomy

import (
	"strings"
	"unicode/utf8"
)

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
