package themedesign

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// Artifact path constants mirror ThemeDesignArtifactBuilder.
const (
	cssPath  = "asset/css/theme-override.css"
	jsonPath = "theme-design.json"
)

// buildDesignJson mirrors ThemeDesignArtifactBuilder::buildDesignJson: it emits
// the deterministic frontend-facing design JSON (navbar / footer / homepage /
// logo / footer_copyright / default_avatar, plus auth_modal when present). The
// bookkeeping fields (theme / updated_at / meta) are deliberately excluded so
// the same design content always produces identical bytes — the idempotency
// basis for the Publisher's sha256 comparison. Go serializes map keys in
// sorted order (v11 json_encode uses insertion order); the wire shape is
// semantically identical and byte-deterministic for a given config.
func buildDesignJson(config DesignConfig) string {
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

// buildOverrideCss mirrors ThemeDesignArtifactBuilder::buildOverrideCss: it
// emits the design override CSS from the color scheme (read from
// attributes.colors, falling back to the indigo defaults per key), the font
// stack and the font size. Invalid values fall back so no malformed CSS is
// ever emitted.
func buildOverrideCss(config DesignConfig) string {
	presets := schemePresets()
	defaults := presets[defaultScheme]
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
// normalizeHex then derive. Non-6-digit hex (including the 5/7-digit forms v10
// passes through) falls back to the fixed pink group.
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
	// v11 accentDerivativeTokens hover: round(c*0.88 + 255*0.12) per channel,
	// blending each channel toward white to lighten the accent.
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

// normalizeHex mirrors ThemeDesignArtifactBuilder::normalizeHex (v10
// normalizeHex:5536): lowercase + trim, expand 3/4-digit shorthand by doubling
// the first three digits, truncate 6+ digits to 6.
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

// buildInfoIni mirrors ThemeDesignService::buildInfoIni (mode=new package meta).
// pbPreset is always non-empty for a mode=new publish because the source is
// asserted to be a Page Builder theme.
func buildInfoIni(name, intro string, now time.Time, pbPreset string) string {
	oneLine := func(v string) string {
		v = strings.ReplaceAll(v, "\r", " ")
		v = strings.ReplaceAll(v, "\n", " ")
		return v
	}
	pb := ""
	if pbPreset != "" {
		pb = "pb_enabled\t= 1\n" + "pb_preset\t= " + oneLine(normalizePresetId(pbPreset)) + "\n"
	}
	return "name\t= " + oneLine(name) + "\n" +
		"lastdate\t= " + now.Format("2006-01-02") + "\n" +
		"version\t= V1.0\n" +
		"engine\t= twig\n" +
		"author\t= Theme Designer\n" +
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
