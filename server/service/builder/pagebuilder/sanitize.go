package pagebuilder

import (
	"crypto/sha1"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
)

// This file ports the v11 block/props/footer/auth-modal sanitizers. All of them
// build fresh maps/slices — they never mutate the caller's maps — so an illegal
// payload merged against a draft cannot pollute the draft it was read from.

// blockIDPattern mirrors v11 PageBuilderBlockSanitizer's id whitelist
// /^[a-z0-9_-]+$/i.
var blockIDPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// heroImagePattern mirrors v11 PageBuilderAuthModalConfig's character whitelist
// for hero_image / hero_image_mobile: keep only [a-zA-Z0-9_/.~%-].
var heroImagePattern = regexp.MustCompile(`[^a-zA-Z0-9_/.~%-]`)

// sanitizeBlocks mirrors v11 PageBuilderBlockSanitizer::sanitizeBlocks: drop
// non-object elements and blocks whose component is not in the whitelist;
// regenerate an invalid/empty id; escape the label; sanitize props against the
// component schema; and recurse into slots. The input is never mutated and the
// output stays JSON-shaped ([]any of map[string]any).
func sanitizeBlocks(blocks []any) []any {
	out := make([]any, 0, len(blocks))
	for _, b := range blocks {
		block, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if s := sanitizeBlock(block); s != nil {
			out = append(out, s)
		}
	}
	return out
}

// sanitizeBlock sanitizes one untrusted block map (mirrors the private
// sanitizeBlock). It returns nil when the block must be dropped.
func sanitizeBlock(block map[string]any) map[string]any {
	comp := stringOf(block["component"])
	if comp == "" {
		return nil
	}
	if _, known := knownComponentIDs[comp]; !known {
		return nil
	}

	id := stringOf(block["id"])
	if id == "" || !blockIDPattern.MatchString(id) {
		sum := sha1Hex(comp + jsonEncode(block))
		id = comp + "_" + sum[:8]
	}

	propsIn, _ := block["props"].(map[string]any)
	label := truncateRunes(gbook.FilterXss(stringOf(block["label"])), 80)
	if label == "" {
		label = comp
	}

	item := map[string]any{
		"id":        id,
		"component": comp,
		"label":     label,
		"enabled":   enabledOf(block),
		"props":     sanitizeProps(componentSchemas[comp], propsIn),
	}

	if slots, ok := block["slots"].(map[string]any); ok && len(slots) > 0 {
		clean := sanitizeSlots(slots)
		if len(clean) > 0 {
			item["slots"] = clean
		}
	} else if slots, ok := block["slots"].([]any); ok && len(slots) > 0 {
		clean := sanitizeSlotList(slots)
		if len(clean) > 0 {
			item["slots"] = clean
		}
	}

	return item
}

// sanitizeSlots sanitizes a named-slot map {slotKey: children[]}. Slot keys are
// kept verbatim (v11 (string)$slotKey). Empty children are dropped.
func sanitizeSlots(slots map[string]any) map[string]any {
	out := map[string]any{}
	for key, children := range slots {
		kids, ok := children.([]any)
		if !ok {
			continue
		}
		clean := sanitizeBlocks(kids)
		if len(clean) > 0 {
			out[key] = clean
		}
	}
	return out
}

// sanitizeSlotList sanitizes a positional slot list [[...], [...]]: the numeric
// indices become string keys ("0","1",...) mirroring PHP's (string)$slotKey
// over a JSON array (v11 columns slots).
func sanitizeSlotList(slots []any) map[string]any {
	out := map[string]any{}
	for i, children := range slots {
		kids, ok := children.([]any)
		if !ok {
			continue
		}
		clean := sanitizeBlocks(kids)
		if len(clean) > 0 {
			out[strconv.Itoa(i)] = clean
		}
	}
	return out
}

// enabledOf mirrors v11 `!isset($block['enabled']) || (bool)$block['enabled']`:
// enabled defaults to true unless the key is present, in which case PHP's
// `(bool)` cast applies (0 / "0" / "" / null / [] are false; "false" and
// non-zero numbers are true).
func enabledOf(block map[string]any) bool {
	v, ok := block["enabled"]
	if !ok {
		return true
	}
	return phpBoolCast(v)
}

// phpBoolCast mirrors PHP's (bool) cast — distinct from FILTER_VALIDATE_BOOLEAN
// (phpBool): false for false, 0, 0.0, "", "0", null and empty arrays; true
// otherwise (including the string "false" and any non-zero number).
func phpBoolCast(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	case string:
		return x != "" && x != "0"
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

// sanitizeProps mirrors v11 PageBuilderPropsSanitizer::sanitize: keep only the
// props keys present in BOTH the schema and the input, coerced to their
// declared type, dropping invalid values. ratio_w/ratio_h are admitted (clamped
// 0..999) when the schema declares card/cover_ratio/ratio traits.
func sanitizeProps(schema map[string]propSchema, props map[string]any) map[string]any {
	out := map[string]any{}
	keys := make([]string, 0, len(schema))
	for k := range schema {
		if _, ok := props[k]; ok {
			keys = append(keys, k)
		}
	}
	sortStrings(keys)

	for _, key := range keys {
		def := schema[key]
		v := sanitizeOne(def, props[key], key)
		if v != nil {
			out[key] = v
		}
	}

	if schemaHasCoverTraits(schema) {
		for _, rk := range []string{"ratio_w", "ratio_h"} {
			if _, ok := props[rk]; !ok {
				continue
			}
			n := phpIntCast(props[rk])
			if n < 0 {
				n = 0
			}
			if n > 999 {
				n = 999
			}
			out[rk] = n
		}
	}

	return out
}

// sanitizeOne coerces one prop value to its schema type. A nil return drops the
// prop (v11 sanitizeOne returning null).
func sanitizeOne(def propSchema, value any, propName string) any {
	switch def.Type {
	case "number":
		n := phpIntCast(value)
		if def.Min != nil && n < *def.Min {
			return nil
		}
		if def.Max != nil && n > *def.Max {
			return nil
		}
		if n <= 0 && (def.Min == nil || *def.Min > 0) {
			return nil
		}
		return n
	case "boolean":
		return phpBool(value)
	case "enum":
		s := ""
		if isScalar(value) {
			s = stringOf(value)
		}
		if s == "" {
			for _, v := range def.Values {
				if v == "" {
					return ""
				}
			}
		}
		for _, v := range def.Values {
			if vs, ok := v.(string); ok && vs == s {
				return s
			}
		}
		return nil
	case "category":
		if s, ok := value.(string); ok && s == "current" {
			return "current"
		}
		n := phpIntCast(value)
		if n >= 0 {
			return n
		}
		return nil
	case "array":
		switch def.Trait {
		case "bottom_nav_items":
			return sanitizeBottomNavItems(value)
		case "ads_grid_items":
			return sanitizeAdsGridItems(value)
		default:
			return nil
		}
	default:
		raw := ""
		if isScalar(value) {
			raw = stringOf(value)
		}
		max := stringMaxLen(def, propName)
		s := truncateRunes(gbook.FilterXss(raw), max)
		if s == "" {
			return nil
		}
		return s
	}
}

// stringMaxLen mirrors v11 PageBuilderPropsSanitizer::stringMaxLen: image / URL
// shaped props admit 2048 chars, ordinary text 200.
func stringMaxLen(def propSchema, propName string) int {
	blob := strings.ToLower(def.Type + " " + def.Trait + " " + propName)
	if def.Type == "image" ||
		strings.Contains(blob, "image") ||
		strings.Contains(blob, "logo") ||
		strings.Contains(blob, "cover") ||
		strings.Contains(blob, "banner") ||
		strings.Contains(blob, "poster") ||
		strings.Contains(blob, "avatar") ||
		strings.Contains(blob, "url") ||
		strings.Contains(blob, "href") ||
		strings.Contains(blob, "src") {
		return 2048
	}
	return 200
}

// schemaHasCoverTraits mirrors v11 PageBuilderPropSchema::schemaHasCoverTraits.
func schemaHasCoverTraits(schema map[string]propSchema) bool {
	for _, def := range schema {
		switch def.Trait {
		case "card", "cover_ratio", "ratio":
			return true
		}
	}
	_, hasCard := schema["card"]
	_, hasRatio := schema["ratio"]
	return hasCard || hasRatio
}

// bottomNavIcons mirrors v11 sanitizeBottomNavItems' icon whitelist.
var bottomNavIcons = []string{"home", "video", "book", "manga", "user", "grid", "compass"}

// sanitizeBottomNavItems mirrors v11 PageBuilderPropsSanitizer::sanitizeBottomNavItems.
func sanitizeBottomNavItems(value any) any {
	rows, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok || len(out) >= 6 {
			continue
		}
		id := strings.TrimSpace(stringOf(row["id"]))
		if id == "" || !blockIDPattern.MatchString(id) {
			continue
		}
		label := truncateRunes(gbook.FilterXss(strings.TrimSpace(stringOf(row["label"]))), 20)
		if label == "" {
			label = "菜单"
		}
		href := strings.TrimSpace(stringOf(row["href"]))
		if href == "/" {
			href = ""
		}
		href = truncateRunes(gbook.FilterXss(href), 2048)
		icon := strings.TrimSpace(stringOf(row["icon"]))
		if !contains(bottomNavIcons, icon) {
			icon = "home"
		}
		out = append(out, map[string]any{
			"id": id, "label": label, "href": href, "icon": icon,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// sanitizeAdsGridItems mirrors v11 PageBuilderPropsSanitizer::sanitizeAdsGridItems.
func sanitizeAdsGridItems(value any) any {
	rows, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok || len(out) >= 24 {
			continue
		}
		// v11 strips illegal chars first, then falls back to ad_{n} when the
		// strip leaves an empty id (e.g. "!!!" -> "ad_1").
		id := nonAlnumPattern.ReplaceAllString(strings.TrimSpace(stringOf(row["id"])), "")
		if id == "" {
			id = "ad_" + strconv.Itoa(len(out)+1)
		}
		label := truncateRunes(gbook.FilterXss(strings.TrimSpace(stringOf(row["label"]))), 100)
		href := truncateRunes(gbook.FilterXss(strings.TrimSpace(stringOf(row["href"]))), 2048)
		cover := truncateRunes(gbook.FilterXss(strings.TrimSpace(stringOf(row["cover"]))), 2048)
		if label == "" && href == "" && cover == "" {
			continue
		}
		out = append(out, map[string]any{
			"id": id, "label": label, "href": href, "cover": cover,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nonAlnumPattern strips anything outside [a-z0-9_-] for ads_grid item ids.
var nonAlnumPattern = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// --- footer normalizer (v11 PageBuilderFooterNormalizer) ---

// defaultBottomNavItems mirrors v11 DEFAULT_BOTTOM_NAV_ITEMS.
var defaultBottomNavItems = []map[string]any{
	{"id": "home", "label": "首页", "href": "", "icon": "home"},
	{"id": "video", "label": "视频", "href": "", "icon": "video"},
	{"id": "novel", "label": "小说", "href": "", "icon": "book"},
	{"id": "manga", "label": "漫画", "href": "", "icon": "manga"},
	{"id": "me", "label": "会员", "href": "", "icon": "user"},
}

// footerNormalizeOpts carries the footer-normaliser options.
type footerNormalizeOpts struct {
	copyright     string
	logo          string
	hideBottomNav bool
}

// normalizeFooterBlocks mirrors v11 PageBuilderFooterNormalizer::normalizeFooterBlocks.
func normalizeFooterBlocks(blocks []any, opts footerNormalizeOpts) []any {
	saved := map[string]map[string]any{}
	for _, b := range blocks {
		block, ok := b.(map[string]any)
		if !ok {
			continue
		}
		comp := stringOf(block["component"])
		if comp == "" {
			continue
		}
		saved[comp] = block
	}

	out := []any{normalizeSiteFooter(saved["site_footer"], opts)}
	if !opts.hideBottomNav {
		bottom := saved["bottom_nav"]
		props := map[string]any{}
		if bottom != nil {
			if p, ok := bottom["props"].(map[string]any); ok {
				props = p
			}
		}
		out = append(out, map[string]any{
			"component": "bottom_nav",
			"props":     normalizeBottomNavProps(props),
		})
	}
	return out
}

// normalizeSiteFooter mirrors v11 PageBuilderFooterNormalizer::normalizeSiteFooter.
func normalizeSiteFooter(footer map[string]any, opts footerNormalizeOpts) map[string]any {
	defaults := map[string]any{
		"variant": "default", "copyright": "", "show_nav": true, "show_friends": true, "logo": "",
	}
	if opts.copyright != "" {
		defaults["copyright"] = opts.copyright
	}
	if opts.logo != "" {
		defaults["logo"] = opts.logo
	}

	if footer == nil || stringOf(footer["component"]) != "site_footer" {
		return map[string]any{"component": "site_footer", "props": defaults}
	}

	// Clone the input props: PHP arrays are value semantics, so normalize must
	// never write back into the caller's footer props map.
	props := map[string]any{}
	if p, ok := footer["props"].(map[string]any); ok {
		props = cloneMap(p)
	}
	for k, v := range defaults {
		if cur, ok := props[k]; !ok || cur == "" || cur == nil {
			props[k] = v
		}
	}
	return map[string]any{"component": "site_footer", "props": props}
}

// normalizeBottomNavProps mirrors v11 PageBuilderFooterNormalizer::normalizeBottomNavProps.
func normalizeBottomNavProps(props map[string]any) map[string]any {
	out := cloneMap(props)
	items, _ := out["items"].([]any)
	if len(items) == 0 {
		out["items"] = cloneBottomNavItems(defaultBottomNavItems)
		return out
	}

	cleaned := make([]map[string]any, 0, len(items))
	for _, r := range items {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(stringOf(row["id"]))
		if id == "" {
			continue
		}
		icon := strings.TrimSpace(stringOf(row["icon"]))
		if !contains(bottomNavIcons, icon) {
			icon = "home"
		}
		cleaned = append(cleaned, map[string]any{
			"id": id, "label": strings.TrimSpace(stringOf(row["label"])),
			"href": strings.TrimSpace(stringOf(row["href"])), "icon": icon,
		})
	}
	if len(cleaned) == 0 {
		out["items"] = cloneBottomNavItems(defaultBottomNavItems)
	} else {
		out["items"] = cleaned
	}
	return out
}

// cloneBottomNavItems deep-copies the default bottom-nav items so a caller
// mutating the returned slice cannot corrupt the package-level default.
func cloneBottomNavItems(items []map[string]any) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, item := range items {
		out[i] = cloneMap(item)
	}
	return out
}

// --- auth modal (v11 PageBuilderAuthModalConfig) ---

// defaultAuthModal mirrors v11 PageBuilderAuthModalConfig::defaults().
func defaultAuthModal() map[string]any {
	return map[string]any{
		"login": map[string]any{
			"welcome": "欢迎回来", "hint": "登录即可收藏、评论与同步观看记录",
			"title_text": "登录 / 注册", "subtitle": "新用户将自动创建账号",
			"hero_image": "", "hero_image_mobile": "",
		},
		"findpass": map[string]any{
			"welcome": "找回密码", "hint": "选择方式验证身份后重置",
			"title_text": "找回密码", "subtitle": "",
			"hero_image": "", "hero_image_mobile": "",
		},
	}
}

// authModalTextKeys are the auth-modal fields that go through filterXss + 200
// truncation (v11 mergeAuthModalConfig).
var authModalTextKeys = []string{"welcome", "hint", "title_text", "subtitle"}

// authModalImageKeys are the auth-modal fields that go through the character
// whitelist.
var authModalImageKeys = []string{"hero_image", "hero_image_mobile"}

// mergeAuthModal mirrors v11 PageBuilderAuthModalConfig::merge: kit defaults
// overlaid with the stored values, sanitized per field.
func mergeAuthModal(stored map[string]any) map[string]any {
	out := defaultAuthModal()
	if stored == nil {
		return out
	}
	for _, section := range []string{"login", "findpass"} {
		sec, ok := stored[section].(map[string]any)
		if !ok {
			continue
		}
		target, _ := out[section].(map[string]any)
		for fk, fv := range sec {
			if contains(authModalTextKeys, fk) {
				target[fk] = truncateRunes(gbook.FilterXss(stringOf(fv)), 200)
			} else if contains(authModalImageKeys, fk) {
				target[fk] = heroImagePattern.ReplaceAllString(stringOf(fv), "")
			}
		}
	}
	return out
}

// --- small PHP-semantics helpers ---

// phpIntCast mirrors PHP's (int) cast: bool -> 0/1, numeric string -> leading
// integer, other scalar -> 0, non-scalar -> 0.
func phpIntCast(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case bool:
		if n {
			return 1
		}
		return 0
	case string:
		return phpStringToInt(n)
	case nil:
		return 0
	default:
		return 0
	}
}

// phpStringToInt mirrors PHP's (int) cast on a string: the longest leading
// run of [0-9+-] digits, else 0 (e.g. "12abc" -> 12, "abc12" -> 0, "3.9" -> 3).
func phpStringToInt(s string) int {
	s = strings.TrimSpace(s)
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n, _ := strconv.Atoi(s[:i])
	return n
}

// phpBool mirrors PHP FILTER_VALIDATE_BOOLEAN (FILTER_NULL_ON_FAILURE) ?? false.
func phpBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "1", "true", "on", "yes":
			return true
		case "0", "false", "off", "no", "":
			return false
		default:
			return false
		}
	case int:
		return b != 0
	case int64:
		return b != 0
	case float64:
		return b != 0
	default:
		return false
	}
}

func isScalar(v any) bool {
	switch v.(type) {
	case string, float64, int, int64, bool, json.Number:
		return true
	default:
		return false
	}
}

// stringOf returns the string form of a scalar value (PHP (string) cast), else "".
func stringOf(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case bool:
		if s {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(s)
	case int64:
		return strconv.FormatInt(s, 10)
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case json.Number:
		return s.String()
	default:
		return ""
	}
}

// truncateRunes mirrors mb_substr(s, 0, n, 'UTF-8'): keep at most n runes.
func truncateRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// sortStrings sorts a string slice in place.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// cloneMap returns a shallow copy of m.
func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// deepCopyAny returns a JSON round-trip deep copy of v. It is used to break map
// aliasing when the sanitizer copies layout_compile / twig_sets out of the
// draft (PHP arrays are value semantics, Go maps are not).
func deepCopyAny(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// sha1Hex returns the hex sha1 of data (used only to regenerate a block id).
func sha1Hex(data string) string {
	sum := sha1.Sum([]byte(data))
	return hexEncode(sum[:])
}

// hexEncode lower-hex encodes raw bytes.
func hexEncode(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, hexdigits[c>>4], hexdigits[c&0xf])
	}
	return string(out)
}

// jsonEncode mirrors PHP json_encode without HTML escaping (used for the block
// id fallback hash).
func jsonEncode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
