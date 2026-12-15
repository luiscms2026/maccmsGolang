package updates

import (
	"regexp"
	"strconv"
	"strings"
)

// SplitList mirrors v11 CollectIngestService::splitList (v10 mac_format_text):
// split on `/ ， | 、 ,`, trim, drop empties, de-duplicate preserving order.
func SplitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case '/', '，', '|', '、', ',':
			return true
		}
		return false
	})
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// ParsePlots mirrors v11 parsePlots: "$$$"-separated plot names paired by
// position with "$$$"-separated plot details (trailing "$" padding trimmed).
func ParsePlots(rawNames, rawDetails string) []Plot {
	rawNames = strings.Trim(rawNames, "$")
	if rawNames == "" {
		return nil
	}
	details := strings.Split(strings.Trim(rawDetails, "$"), "$$$")
	names := strings.Split(rawNames, "$$$")
	plots := make([]Plot, 0, len(names))
	for i, name := range names {
		detail := ""
		if i < len(details) {
			detail = details[i]
		}
		plots = append(plots, Plot{Name: strings.TrimSpace(name), Detail: detail})
	}
	return plots
}

// intval mirrors the PHP (int) cast used by v11 for serial/total/isend: parse
// an optional sign and the leading digit run, ignoring any trailing garbage.
func intval(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	i := 0
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i++
	}
	n := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		i++
	}
	if neg {
		return -n
	}
	return n
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit
// (PHP ctype_digit on the single-byte subset v11 uses for year/serial).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func itoa(v int) string { return strconv.Itoa(v) }

var tagRe = regexp.MustCompile(`(?s)<[^>]*>`)

// stripTags is a minimal approximation of PHP strip_tags for the blurb
// fallback: it removes all <...> spans. It is intentionally not a full HTML
// parser; the ingest pipeline may substitute a stricter sanitizer.
func stripTags(s string) string {
	return tagRe.ReplaceAllString(s, "")
}

// firstRunes returns the first n runes of s (PHP mb_substr(..., 0, n)).
func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func strSliceEq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func mergeUnique(base, extra []string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, s := range extra {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func plotNames(plots []Plot) []string {
	out := make([]string, len(plots))
	for i, p := range plots {
		out[i] = p.Name
	}
	return out
}

func cloneURLs(urls []SourceURL) []SourceURL {
	out := make([]SourceURL, len(urls))
	copy(out, urls)
	return out
}

func unionURLs(old, incoming []SourceURL) []SourceURL {
	seen := make(map[string]struct{}, len(old)+len(incoming))
	out := make([]SourceURL, 0, len(old)+len(incoming))
	for _, u := range old {
		key := u.Name + "\x00" + u.URL
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}
	for _, u := range incoming {
		key := u.Name + "\x00" + u.URL
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}
	return out
}

func urlsEqual(a, b []SourceURL) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
