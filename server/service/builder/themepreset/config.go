package themepreset

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Artifact path constants mirror ThemeDesignArtifactBuilder (v11
// ThemeDesignArtifactBuilder::CSS_PATH / JSON_PATH).
const (
	cssPath  = "asset/css/theme-override.css"
	jsonPath = "theme-design.json"
)

// scheme / font constants mirror ThemeDesignSanitizer.
const (
	defaultScheme   = "indigo"
	defaultFont     = "Inter, 'Noto Sans SC', system-ui, sans-serif"
	fontSizeMin     = 12
	fontSizeMax     = 22
	fontSizeDef     = 16
	presetDefaultId = "preset-clean"
)

// effectiveSectionKeys mirrors ThemeDesignSanitizer::EFFECTIVE_SECTION_KEYS:
// the subset of the section catalogue the default theme actually renders,
// used by buildDefaults.
var effectiveSectionKeys = []string{
	"hero", "vod_hot", "vod_latest", "art_list", "topic_list",
	"live_list", "manga_list", "rank_modules",
}

// colorKeys mirrors ThemeDesignSanitizer::COLOR_KEYS.
var colorKeys = []string{"accent", "accent_ink", "bg", "surface", "surface_2", "text", "text_muted", "border"}

// indigoColors mirrors ThemeDesignSanitizer::schemePresets()['indigo'] — the
// default colour scheme used by buildDefaults and as the override-CSS fallback.
var indigoColors = map[string]string{
	"accent": "#4f46e5", "accent_ink": "#ffffff", "bg": "#f4f6f9", "surface": "#ffffff",
	"surface_2": "#eef1f6", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e5e8ee",
}

// buildDefaults mirrors ThemeDesignService::buildDefaults (the factory-default
// design config). The navbar type_ids in v11 come from the enabled top-level
// types (a D03 catalog read); this slice defaults them to empty and documents
// the dependency as a wiring gap. `theme` is set by the caller.
func buildDefaults(dir string) map[string]any {
	var sections []any
	for _, key := range effectiveSectionKeys {
		sections = append(sections, map[string]any{"key": key, "enabled": true})
	}
	return map[string]any{
		"theme":      dir,
		"updated_at": int64(0),
		"attributes": map[string]any{
			"preset_id":        presetDefaultId,
			"pb_shell":         "thin",
			"color_scheme":     defaultScheme,
			"colors":           cloneStringMap(indigoColors),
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

// buildDesignJson mirrors ThemeDesignArtifactBuilder::buildDesignJson: the
// deterministic frontend-facing design JSON (navbar / footer / homepage / logo
// / footer_copyright / default_avatar, plus auth_modal when present). The
// bookkeeping fields (theme / updated_at / meta) are deliberately excluded so
// the same design content always produces identical bytes. Go serializes map
// keys in sorted order; the wire shape is semantically identical and
// byte-deterministic for a given config.
func buildDesignJson(config map[string]any) string {
	attributes := asAnyMap(config["attributes"])

	navbar := config["navbar"]
	if navbar == nil {
		navbar = map[string]any{"type_ids": []int64{}, "links": []any{}}
	}
	footer := config["footer"]
	if footer == nil {
		footer = map[string]any{"links": []any{}}
	}
	homepage := config["homepage"]
	if homepage == nil {
		homepage = map[string]any{"sections": []any{}}
	}

	data := map[string]any{
		"navbar":           navbar,
		"footer":           footer,
		"homepage":         homepage,
		"logo":             scalarString(attributes["logo"]),
		"footer_copyright": scalarString(attributes["footer_copyright"]),
		"default_avatar":   scalarString(attributes["default_avatar"]),
	}
	if am, ok := config["auth_modal"].(map[string]any); ok {
		data["auth_modal"] = am
	}

	return string(marshalJSON(data))
}

// buildOverrideCss mirrors ThemeDesignArtifactBuilder::buildOverrideCss: the
// design override CSS from the colour scheme (read from attributes.colors,
// falling back to the indigo defaults per key), the font stack and the font
// size. Invalid values fall back so no malformed CSS is ever emitted.
func buildOverrideCss(config map[string]any) string {
	defaults := indigoColors
	attributes := asAnyMap(config["attributes"])
	colors, _ := asStringMap(attributes["colors"])

	c := make(map[string]string, len(colorKeys))
	for _, key := range colorKeys {
		val := colors[key]
		if validHex(val) {
			c[key] = val
		} else {
			c[key] = defaults[key]
		}
	}

	font := strings.TrimSpace(scalarString(attributes["font_family"]))
	if font == "" || strings.ContainsAny(font, "<>{};") {
		font = defaultFont
	}
	fontSize := fontSizeDef
	if n := phpInt(attributes["font_size"]); n >= fontSizeMin && n <= fontSizeMax {
		fontSize = n
	}

	derived := accentDerivativeCssFragment(c["accent"])

	return ":root{" +
		"--c-accent:" + c["accent"] + ";" +
		"--c-accent-ink:" + c["accent_ink"] + ";" +
		derived +
		"--c-bg:" + c["bg"] + ";" +
		"--c-surface:" + c["surface"] + ";" +
		"--c-surface-2:" + c["surface_2"] + ";" +
		"--c-text:" + c["text"] + ";" +
		"--c-text-muted:" + c["text_muted"] + ";" +
		"--c-border:" + c["border"] + ";" +
		"--font-base:" + font + ";" +
		"--font-head:" + font + ";" +
		"}\n" +
		"html{font-size:" + itoa(fontSize) + "px}\n" +
		".bstem{--c-accent:" + c["accent"] + ";--c-accent-ink:" + c["accent_ink"] + ";" + derived + "}\n"
}

// accentDerivativeCssFragment mirrors ThemeDesignArtifactBuilder's accent
// derivative tokens (explicit rgba, avoiding CSS color-mix in dark mode).
func accentDerivativeCssFragment(accentHex string) string {
	d := accentDerivativeTokens(accentHex)
	return "--c-accent-hover:" + d["hover"] + ";" +
		"--c-accent-soft:" + d["soft"] + ";" +
		"--c-accent-tint:" + d["tint"] + ";" +
		"--c-accent-glow:" + d["glow"] + ";" +
		"--c-accent-border:" + d["border"] + ";" +
		"--c-accent-border-strong:" + d["border_strong"] + ";" +
		"--c-accent-focus-ring:" + d["focus_ring"] + ";"
}

// accentHex6Re matches a normalized 6-digit hex accent (#rrggbb).
var accentHex6Re = regexp.MustCompile(`^#([0-9a-f]{6})$`)

// accentDerivativeTokens mirrors ThemeDesignArtifactBuilder::accentDerivativeTokens:
// normalizeHex then derive. Non-6-digit hex falls back to the fixed pink group.
func accentDerivativeTokens(accentHex string) map[string]string {
	fallback := map[string]string{
		"hover":         "#ff85a8",
		"soft":          "rgba(251, 114, 153, 0.12)",
		"tint":          "rgba(251, 114, 153, 0.28)",
		"glow":          "rgba(251, 114, 153, 0.25)",
		"border":        "rgba(251, 114, 153, 0.18)",
		"border_strong": "rgba(251, 114, 153, 0.35)",
		"focus_ring":    "rgba(251, 114, 153, 0.55)",
	}
	hex := normalizeHex(accentHex)
	m := accentHex6Re.FindStringSubmatch(hex)
	if m == nil {
		return fallback
	}
	r, g, b := hexRGB(m[1])
	lighten := func(c int) int { return int(math.Round(float64(c)*0.88 + 255*0.12)) }
	return map[string]string{
		"hover":         rgbHex(lighten(r), lighten(g), lighten(b)),
		"soft":          fmt.Sprintf("rgba(%d, %d, %d, 0.12)", r, g, b),
		"tint":          fmt.Sprintf("rgba(%d, %d, %d, 0.28)", r, g, b),
		"glow":          fmt.Sprintf("rgba(%d, %d, %d, 0.25)", r, g, b),
		"border":        fmt.Sprintf("rgba(%d, %d, %d, 0.18)", r, g, b),
		"border_strong": fmt.Sprintf("rgba(%d, %d, %d, 0.35)", r, g, b),
		"focus_ring":    fmt.Sprintf("rgba(%d, %d, %d, 0.55)", r, g, b),
	}
}

// hexNormalizeRe matches v11 normalizeHex input: '#' + 3..8 lowercase hex.
var hexNormalizeRe = regexp.MustCompile(`^#([0-9a-f]{3,8})$`)

// normalizeHex mirrors ThemeDesignArtifactBuilder::normalizeHex: lowercase +
// trim, expand 3/4-digit shorthand by doubling the first three digits, truncate
// 6+ digits to 6.
func normalizeHex(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	m := hexNormalizeRe.FindStringSubmatch(value)
	if m == nil {
		return value
	}
	h := m[1]
	switch len(h) {
	case 3, 4:
		h = string(h[0]) + string(h[0]) + string(h[1]) + string(h[1]) + string(h[2]) + string(h[2])
	default:
		h = h[:6]
	}
	return "#" + h
}

// buildInfoIni mirrors ThemeDesignService::buildInfoIni for createFromPreset
// (author "Theme AI"). pbPreset is always non-empty after normalization.
func buildInfoIni(name, intro string, now time.Time, pbPreset string) string {
	oneLine := func(v string) string {
		v = strings.ReplaceAll(v, "\r", " ")
		v = strings.ReplaceAll(v, "\n", " ")
		return v
	}
	pb := ""
	if pbPreset != "" {
		pb = "pb_enabled\t= 1\n" + "pb_preset\t= " + oneLine(pbPreset) + "\n"
	}
	return "name\t= " + oneLine(name) + "\n" +
		"lastdate\t= " + now.Format("2006-01-02") + "\n" +
		"version\t= V1.0\n" +
		"engine\t= twig\n" +
		"author\t= Theme AI\n" +
		"intro\t= " + oneLine(intro) + "\n" +
		pb
}

// marshalJSON encodes v the way v11 json_encode(..., JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES) does: no HTML escaping, no trailing newline.
func marshalJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func hexRGB(hex string) (int, int, int) {
	var r, g, b int
	fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
	return r, g, b
}

func rgbHex(r, g, b int) string {
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

// hexColorRe mirrors ThemeDesignSanitizer::validHex: '#' + 3..8 hex digits.
var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

func validHex(v string) bool { return hexColorRe.MatchString(v) }

func asAnyMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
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

// scalarString mirrors the PHP cast `is_scalar($v) ? (string)$v : ""`.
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
// parse the leading sign+digits and stop at the first non-digit.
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

func itoa(n int) string { return strconv.Itoa(n) }
