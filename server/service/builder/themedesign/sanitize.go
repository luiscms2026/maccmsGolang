package themedesign

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Wizard-step sanitization mirrors v11 ThemeDesignSanitizer. The A-segment
// wizard steps (attributes / navbar / footer / site_chrome / homepage with
// `sections`) and the self-contained auth_modal step are implemented here; the
// Page Builder branches (page / preset / preset_reset / homepage with `page`)
// are wired by the service to the pagebuilder package. The XSS filter mirrors
// v11 GbookText::filterXss (strip_tags, then htmlspecialchars with ENT_QUOTES,
// with the URL-form branch only strip_tags-ing).

// colorKeys mirrors ThemeDesignSanitizer::COLOR_KEYS.
var colorKeys = []string{"accent", "accent_ink", "bg", "surface", "surface_2", "text", "text_muted", "border"}

// scheme / font constants mirror ThemeDesignSanitizer.
const (
	defaultScheme = "indigo"
	defaultFont   = "Inter, 'Noto Sans SC', system-ui, sans-serif"
	fontSizeMin   = 12
	fontSizeMax   = 22
	fontSizeDef   = 16
)

// presetCatalog mirrors ThemePreset::CATALOG; normalizePresetId falls back to
// presetDefaultId for anything outside it (ThemePreset::DEFAULT_ID).
const presetDefaultId = "preset-clean"

var presetCatalog = []string{"preset-clean", "preset-sidebar", "preset-np2"}

// normalizePresetId mirrors ThemePreset::normalizeId: lowercase+trim, fall back
// to preset-clean when empty or not in the catalog.
func normalizePresetId(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range presetCatalog {
		if id == p {
			return id
		}
	}
	return presetDefaultId
}

// fontStacks mirrors ThemeDesignSanitizer::FONT_STACKS values (the write-in
// draft value; the i18n label keys are dropped for this slice).
var fontStacks = map[string]struct{}{
	"Inter, 'Noto Sans SC', system-ui, sans-serif":    {},
	"'Noto Sans SC', system-ui, sans-serif":           {},
	"'Microsoft YaHei','微软雅黑', system-ui, sans-serif": {},
	"Georgia,'Noto Serif SC', serif":                  {},
	"KaiTi,'楷体',STKaiti,'华文楷体',KaiTi_GB2312,serif":    {},
	"system-ui,-apple-system,'Segoe UI', sans-serif":  {},
}

// schemePresets mirrors ThemeDesignSanitizer::schemePresets (7 presets, 8
// colors each).
func schemePresets() map[string]map[string]string {
	return map[string]map[string]string{
		"indigo": {
			"accent": "#4f46e5", "accent_ink": "#ffffff", "bg": "#f4f6f9", "surface": "#ffffff",
			"surface_2": "#eef1f6", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e5e8ee",
		},
		"ocean": {
			"accent": "#0ea5e9", "accent_ink": "#ffffff", "bg": "#f3f7fb", "surface": "#ffffff",
			"surface_2": "#eaf2f9", "text": "#0f2233", "text_muted": "#5b7488", "border": "#dbe7f1",
		},
		"sunset": {
			"accent": "#f97316", "accent_ink": "#ffffff", "bg": "#fbf6f2", "surface": "#ffffff",
			"surface_2": "#f6ece3", "text": "#2a1d14", "text_muted": "#8a7160", "border": "#ecdfd3",
		},
		"forest": {
			"accent": "#16a34a", "accent_ink": "#ffffff", "bg": "#f3f8f4", "surface": "#ffffff",
			"surface_2": "#e9f2ec", "text": "#14241a", "text_muted": "#5c7466", "border": "#d7e7dc",
		},
		"rose": {
			"accent": "#e11d48", "accent_ink": "#ffffff", "bg": "#fbf3f5", "surface": "#ffffff",
			"surface_2": "#f6e7ec", "text": "#2a141b", "text_muted": "#8a6070", "border": "#ecd5dd",
		},
		"slate": {
			"accent": "#475569", "accent_ink": "#ffffff", "bg": "#f4f5f7", "surface": "#ffffff",
			"surface_2": "#eceef2", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e2e5ea",
		},
		"midnight": {
			"accent": "#e50914", "accent_ink": "#ffffff", "bg": "#0f1115", "surface": "#171a21",
			"surface_2": "#1e222b", "text": "#e8eaed", "text_muted": "#9aa0a8", "border": "#2a2f3a",
		},
	}
}

// sectionKeys mirrors ThemeDesignSanitizer::SECTION_KEYS (the full catalogue);
// effectiveSectionKeys is the subset the default theme actually renders
// (ThemeDesignSanitizer::EFFECTIVE_SECTION_KEYS), used by buildDefaults.
var sectionKeys = []string{
	"hero", "vod_hot", "vod_latest", "rank_week", "art_list", "topic_list",
	"live_list", "manga_list", "rank_modules", "website_list", "gbook_list",
}

var effectiveSectionKeys = []string{
	"hero", "vod_hot", "vod_latest", "art_list", "topic_list",
	"live_list", "manga_list", "rank_modules",
}

var sectionKeySet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(sectionKeys))
	for _, k := range sectionKeys {
		m[k] = struct{}{}
	}
	return m
}()

// hexColorRe mirrors ThemeDesignSanitizer::validHex: '#' + 3..8 hex digits.
var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

func validHex(v string) bool { return hexColorRe.MatchString(v) }

// sanitizeWizardStep mirrors ThemeDesignSanitizer::sanitizeWizardStep for the
// attributes / navbar / footer / homepage (sections) steps. It returns the
// sanitized key subset; the caller merges it into the draft. Unknown steps
// return an empty map (v11 behavior).
func sanitizeWizardStep(step string, data map[string]any) (map[string]any, error) {
	switch step {
	case "attributes":
		return sanitizeAttributes(data), nil
	case "navbar":
		return map[string]any{
			"type_ids": sanitizeTypeIds(data["type_ids"]),
			"links":    sanitizeDesignLinks(data["links"], true, 8),
		}, nil
	case "footer":
		return map[string]any{
			"type_ids": sanitizeTypeIds(data["type_ids"]),
			"links":    sanitizeDesignLinks(data["links"], false, 0),
		}, nil
	case "homepage":
		return sanitizeHomepageStep(data)
	default:
		return map[string]any{}, nil
	}
}

// sanitizeAttributes mirrors ThemeDesignSanitizer::sanitizeAttributes.
func sanitizeAttributes(data map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"logo", "footer_copyright", "default_avatar"} {
		v, ok := data[key]
		if !ok {
			continue
		}
		if key == "footer_copyright" {
			out[key] = sanitizeFooterCopyright(v)
		} else {
			out[key] = sanitizeUploadedImage(v)
		}
	}

	presets := schemePresets()
	if v, ok := data["color_scheme"]; ok {
		scheme := strings.TrimSpace(scalarString(v))
		switch {
		case scheme == "custom":
			out["color_scheme"] = "custom"
		case presets[scheme] != nil:
			out["color_scheme"] = scheme
			out["colors"] = cloneStringMap(presets[scheme])
		}
	}

	if v, ok := data["colors"]; ok {
		if colors, ok := asStringMap(v); ok {
			picked := map[string]string{}
			for _, key := range colorKeys {
				val := colors[key]
				if validHex(val) {
					picked[key] = val
				}
			}
			if len(picked) > 0 {
				merged := cloneStringMap(presets[defaultScheme])
				for k, c := range picked {
					merged[k] = c
				}
				out["colors"] = merged
				if _, hasScheme := out["color_scheme"]; !hasScheme {
					out["color_scheme"] = "custom"
				}
			}
		}
	}

	if v, ok := data["font_family"]; ok {
		font := strings.TrimSpace(scalarString(v))
		if _, ok := fontStacks[font]; ok {
			out["font_family"] = font
		}
	}

	if v, ok := data["font_size"]; ok {
		size := phpInt(v)
		if size >= fontSizeMin && size <= fontSizeMax {
			out["font_size"] = size
		}
	}

	return out
}

// sanitizeSiteChromeAttributes mirrors
// ThemeDesignSanitizer::sanitizeSiteChromeAttributes (the attributes sub-object
// of the site_chrome step).
func sanitizeSiteChromeAttributes(attributes map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"logo", "footer_copyright", "default_avatar"} {
		v, ok := attributes[key]
		if !ok {
			continue
		}
		if key == "footer_copyright" {
			out[key] = sanitizeFooterCopyright(v)
		} else {
			out[key] = sanitizeUploadedImage(v)
		}
	}
	return out
}

// sanitizeHomepageStep mirrors ThemeDesignSanitizer::sanitizeHomepageStep: the
// sections must be an array of objects whose `key` is in the catalogue (or a
// custom section) and unique; anything else is validation_failed (issue #786 —
// unknown/duplicate sections are not silently dropped).
func sanitizeHomepageStep(data map[string]any) (map[string]any, error) {
	raw, ok := data["sections"]
	if !ok {
		return nil, ErrValidation
	}
	list, ok := asMapList(raw)
	if !ok {
		return nil, ErrValidation
	}

	seen := map[string]bool{}
	for _, item := range list {
		if isCustomHomepageSection(item) {
			continue
		}
		key := homepageSectionKey(item)
		if _, ok := sectionKeySet[key]; !ok || seen[key] {
			return nil, ErrValidation
		}
		seen[key] = true
	}

	return map[string]any{"sections": sanitizeHomepageSections(list)}, nil
}

// sanitizeHomepageSections mirrors ThemeDesignSanitizer::sanitizeHomepageSections
// (the per-section field whitelist; lenient for migrations/theme-AI).
func sanitizeHomepageSections(list []map[string]any) []any {
	var sections []any
	seen := map[string]bool{}
	custom := 0
	for _, item := range list {
		isCustom := isCustomHomepageSection(item)
		var key string
		if isCustom {
			custom++
			key = "custom_" + itoa(custom)
		} else {
			key = homepageSectionKey(item)
			if _, ok := sectionKeySet[key]; !ok || seen[key] {
				continue
			}
			seen[key] = true
		}

		enabled := true
		switch e := item["enabled"].(type) {
		case bool:
			enabled = e
		case int, int64, float64:
			enabled = !(phpInt(e) == 0)
		case string:
			enabled = !(e == "0" || e == "false")
		}
		section := map[string]any{"key": key, "enabled": enabled}

		if v, ok := item["num"]; ok && phpIsNumeric(v) {
			if n := phpInt(v); n >= 1 && n <= 30 {
				section["num"] = n
			}
		}
		if v, ok := item["layout"]; ok {
			layout := strings.ToLower(strings.TrimSpace(scalarString(v)))
			if layout == "slider" || layout == "grid" || layout == "list" {
				section["layout"] = layout
			}
		}
		if v, ok := item["by"]; ok {
			by := strings.ToLower(strings.TrimSpace(scalarString(v)))
			if by == "hits" || by == "time" || by == "score" {
				section["by"] = by
			}
		}
		if v, ok := item["period"]; ok {
			period := strings.ToLower(strings.TrimSpace(scalarString(v)))
			if period == "day" || period == "week" || period == "month" || period == "all" {
				section["period"] = period
			}
		}
		if v, ok := item["type_id"]; ok && phpIsNumeric(v) {
			if n := phpInt(v); n > 0 {
				section["type_id"] = n
			}
		}
		if isCustom {
			section["custom"] = true
			ctype := "vod"
			if v, ok := item["content_type"]; ok {
				c := strings.ToLower(strings.TrimSpace(scalarString(v)))
				if c == "vod" || c == "art" || c == "manga" || c == "rank" {
					ctype = c
				}
			}
			section["content_type"] = ctype
			section["title"] = truncateRunes(stripTags(scalarString(item["title"])), 60)
		}

		sections = append(sections, section)
	}
	return sections
}

// sanitizeTypeIds mirrors ThemeDesignSanitizer::sanitizeTypeIds: integerize
// with PHP (int) cast semantics, keep positives, dedupe by first occurrence.
func sanitizeTypeIds(raw any) []int64 {
	list, ok := toScalarList(raw)
	if !ok {
		return []int64{}
	}
	seen := map[int64]bool{}
	var out []int64
	for _, id := range list {
		n := int64(phpInt(id))
		if n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// sanitizeDesignLinks mirrors ThemeDesignSanitizer::sanitizeDesignLinks. cap>0
// limits the top-level link count (navbar caps at 8, v11 issue #2024); cap<=0
// means no limit.
func sanitizeDesignLinks(raw any, withChildren bool, cap int) []any {
	list, ok := asMapList(raw)
	if !ok {
		return []any{}
	}
	var links []any
	for _, link := range list {
		text := truncateRunes(filterXss(scalarString(link["text"])), 100)
		url := sanitizeGlobalLogo(link["url"])
		row := map[string]any{"text": text, "url": url}

		if withChildren {
			if text == "" {
				continue
			}
			children := sanitizeDesignLinks(link["children"], false, 0)
			if len(children) > 24 {
				children = children[:24]
			}
			if len(children) > 0 {
				row["children"] = children
			}
		} else if text == "" && url == "" {
			continue
		}

		links = append(links, row)
	}
	if cap > 0 && len(links) > cap {
		links = links[:cap]
	}
	return links
}

// protocolRelativeRe matches v11 sanitizeGlobalLogo's URL-keep test
// `#^(https?:)?//#i` — protocol-relative or scheme-prefixed `//`.
var protocolRelativeRe = regexp.MustCompile(`(?i)^(https?:)?//`)

// safePathRe strips every character outside [a-zA-Z0-9_/.-] while preserving
// the original case, matching v11 `/[^a-z0-9_\/.\-]/i` (the /i flag keeps
// uppercase letters rather than lowercasing them).
var safePathRe = regexp.MustCompile(`[^a-zA-Z0-9_/.\-]`)

// sanitizeGlobalLogo mirrors ThemeDesignSanitizer::sanitizeGlobalLogo: XSS
// filter, then keep URLs / absolute-or-dot-relative paths verbatim (truncated
// to 500 runes), otherwise drop every unsafe character.
func sanitizeGlobalLogo(raw any) string {
	logo := strings.TrimSpace(filterXss(scalarString(raw)))
	if logo == "" {
		return ""
	}
	if protocolRelativeRe.MatchString(logo) || logo[0] == '/' || logo[0] == '.' {
		return truncateRunes(logo, 500)
	}
	return truncateRunes(safePathRe.ReplaceAllString(logo, ""), 500)
}

// sanitizeUploadedImage mirrors ThemeDesignSanitizer::sanitizeUploadedImage:
// sanitize, then canonicalize an upload URL to its storage key.
func sanitizeUploadedImage(raw any) string {
	return canonicalUploadReference(sanitizeGlobalLogo(raw))
}

// canonicalUploadReference mirrors LegacyUploadUrl::canonicalUploadReference.
var storageUploadRe = regexp.MustCompile(`(?i)^https?://[^/]+/storage/(uploads?/.+)$`)

func canonicalUploadReference(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if m := storageUploadRe.FindStringSubmatch(value); m != nil {
		return m[1]
	}
	if strings.HasPrefix(value, "/storage/") {
		key := strings.TrimLeft(strings.TrimPrefix(value, "/storage/"), "/")
		if strings.HasPrefix(key, "upload/") || strings.HasPrefix(key, "uploads/") {
			return key
		}
	}
	return value
}

// sanitizeFooterCopyright mirrors ThemeDesignSanitizer::sanitizeFooterCopyright:
// GbookText::filterXss then mb_substr to 500 runes.
func sanitizeFooterCopyright(raw any) string {
	return truncateRunes(filterXss(scalarString(raw)), 500)
}

// authModalDefaults mirrors PageBuilderAuthModalConfig::defaults.
func authModalDefaults() map[string]map[string]string {
	return map[string]map[string]string{
		"login": {
			"welcome":           "欢迎回来",
			"hint":              "登录即可收藏、评论与同步观看记录",
			"title_text":        "登录 / 注册",
			"subtitle":          "新用户将自动创建账号",
			"hero_image":        "",
			"hero_image_mobile": "",
		},
		"findpass": {
			"welcome":           "找回密码",
			"hint":              "选择方式验证身份后重置",
			"title_text":        "找回密码",
			"subtitle":          "",
			"hero_image":        "",
			"hero_image_mobile": "",
		},
	}
}

// heroImageRe strips characters outside v11's whitelist for hero_image /
// hero_image_mobile (`/[^a-zA-Z0-9_\\/.\\-~%]/`).
var heroImageRe = regexp.MustCompile(`[^a-zA-Z0-9_/.\-~%]`)

// sanitizeAuthModal mirrors PageBuilderAuthModalConfig::merge: kit defaults
// overlaid with the submitted values (welcome/hint/title_text/subtitle pass
// filterXss + 200-rune cap; hero images strip to the path charset). The result
// is a map[string]any (nested map[string]any) so it stays homogeneous with the
// rest of DesignConfig through JSON round-trips.
func sanitizeAuthModal(raw any) map[string]any {
	defaults := authModalDefaults()
	out := map[string]any{}
	for section, fields := range defaults {
		sub := map[string]any{}
		for k, v := range fields {
			sub[k] = v
		}
		out[section] = sub
	}

	m, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	for _, section := range []string{"login", "findpass"} {
		sub, ok := m[section].(map[string]any)
		if !ok {
			continue
		}
		target, _ := out[section].(map[string]any)
		for fk, fv := range sub {
			switch fk {
			case "welcome", "hint", "title_text", "subtitle":
				target[fk] = truncateRunes(filterXss(scalarString(fv)), 200)
			case "hero_image", "hero_image_mobile":
				target[fk] = heroImageRe.ReplaceAllString(scalarString(fv), "")
			}
		}
	}
	return out
}

// buildDefaults mirrors ThemeDesignService::buildDefaults. The navbar type_ids
// in v11 come from the enabled top-level types (a D03 catalog read); this slice
// defaults them to empty and documents the dependency as a wiring gap.
func buildDefaults(dir string) DesignConfig {
	var sections []any
	for _, key := range effectiveSectionKeys {
		sections = append(sections, map[string]any{"key": key, "enabled": true})
	}
	return DesignConfig{
		"theme":      dir,
		"updated_at": int64(0),
		"attributes": map[string]any{
			"preset_id":        presetDefaultId,
			"pb_shell":         "thin",
			"color_scheme":     defaultScheme,
			"colors":           cloneStringMap(schemePresets()[defaultScheme]),
			"font_family":      defaultFont,
			"font_size":        int64(fontSizeDef),
			"logo":             "",
			"footer_copyright": "",
			"default_avatar":   "",
		},
		"navbar":   map[string]any{"type_ids": []int64{}, "links": []any{}},
		"footer":   map[string]any{"links": []any{}},
		"homepage": map[string]any{"sections": sections},
	}
}

// isCustomHomepageSection mirrors ThemeDesignSanitizer::isCustomHomepageSection.
var customKeyRe = regexp.MustCompile(`^custom_\d+$`)

func isCustomHomepageSection(item map[string]any) bool {
	switch flag := item["custom"].(type) {
	case bool:
		if flag {
			return true
		}
	case int, int64, float64:
		if phpInt(flag) == 1 {
			return true
		}
	case string:
		if flag == "1" || flag == "true" {
			return true
		}
	}
	key := scalarString(item["key"])
	if key == "custom" {
		return true
	}
	return customKeyRe.MatchString(key)
}

// homepageSectionKey mirrors ThemeDesignSanitizer::homepageSectionKey.
func homepageSectionKey(item map[string]any) string {
	return strings.TrimSpace(scalarString(item["key"]))
}

// --- small typed helpers shared by the sanitizer and service ---

// scalarString mirrors the PHP cast `is_scalar($v) ? (string)$v : ""` (empty string for non-scalars).
func scalarString(v any) string {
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
	case int32:
		return strconv.FormatInt(int64(s), 10)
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

// phpInt mirrors PHP `(int)` cast: floats truncate toward zero; numeric strings
// parse the leading sign+digits and stop at the first non-digit; everything
// else is 0.
func phpInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case uint64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
		if f, err := n.Float64(); err == nil {
			return int(f)
		}
		return 0
	case string:
		return parseLeadingInt(n)
	default:
		return 0
	}
}

// parseLeadingInt parses a leading optional sign and decimal digits of s,
// mirroring PHP (int) cast on a numeric string.
func parseLeadingInt(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	i := 0
	sign := 1
	if s[0] == '+' || s[0] == '-' {
		if s[0] == '-' {
			sign = -1
		}
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	val := 0
	for j := start; j < i; j++ {
		val = val*10 + int(s[j]-'0')
	}
	return sign * val
}

// phpIsNumeric mirrors PHP is_numeric: int/float and numeric strings.
func phpIsNumeric(v any) bool {
	switch n := v.(type) {
	case int, int32, int64, uint64, float64, json.Number:
		return true
	case string:
		return numericStringRe.MatchString(strings.TrimSpace(n))
	default:
		return false
	}
}

var numericStringRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// toScalarList coerces a JSON array of scalars for sanitizeTypeIds.
func toScalarList(v any) ([]any, bool) {
	switch list := v.(type) {
	case []any:
		return list, true
	case []string:
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = s
		}
		return out, true
	case []int64:
		out := make([]any, len(list))
		for i, n := range list {
			out[i] = n
		}
		return out, true
	case []float64:
		out := make([]any, len(list))
		for i, n := range list {
			out[i] = n
		}
		return out, true
	case nil:
		return []any{}, true
	default:
		return nil, false
	}
}

func asMapList(v any) ([]map[string]any, bool) {
	switch list := v.(type) {
	case []map[string]any:
		return list, true
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	case nil:
		return []map[string]any{}, true
	default:
		return nil, false
	}
}

func asStringMap(v any) (map[string]string, bool) {
	switch m := v.(type) {
	case map[string]string:
		return m, true
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, val := range m {
			s, ok := val.(string)
			if !ok {
				return nil, false
			}
			out[k] = s
		}
		return out, true
	default:
		return nil, false
	}
}

func cloneStringMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// --- XSS filter, mirroring v11 GbookText::filterXss ---

var (
	// urlSchemeRe matches v11 `^(https?://|ftp://|//|mac:)` (case-insensitive).
	urlSchemeRe = regexp.MustCompile(`(?i)^(https?://|ftp://|//|mac:)`)
	// domainRe matches v11 `^[a-zA-Z0-9][a-zA-Z0-9\-\.]*\.[a-zA-Z]{2,}(\/|\?|&|=|$)`.
	domainRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9\-\.]*\.[a-zA-Z]{2,}(\/|\?|&|=|$)`)
)

// filterXss mirrors v11 GbookText::filterXss: URL-form text is only
// strip_tags-ed; everything else is htmlspecialchars(strip_tags(...)) with
// ENT_QUOTES. The output is trimmed.
func filterXss(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		isURL := urlSchemeRe.MatchString(trimmed) ||
			strings.Contains(trimmed, "://") ||
			domainRe.MatchString(trimmed)
		if isURL {
			return strings.TrimSpace(stripTags(trimmed))
		}
	}
	return strings.TrimSpace(htmlspecialchars(stripTags(trimmed)))
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// stripTags removes HTML-ish tags (PHP strip_tags, the conservative structural
// filter used by v11 GbookText::filterXss).
func stripTags(s string) string { return tagRe.ReplaceAllString(s, "") }

// htmlspecialchars escapes & " ' < > the way PHP htmlspecialchars(..., ENT_QUOTES)
// does (double_encode=true, PHP >= 8.1 single-quote form &#039;).
func htmlspecialchars(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#039;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n Unicode code points (PHP mb_substr).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func itoa(n int) string { return strconv.Itoa(n) }
