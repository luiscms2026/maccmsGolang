package playerconfig

import (
	"testing"
)

func TestNormalizeOptionsWhitelist(t *testing.T) {
	langs := LangPolicy{}
	// unknown top-level option key → 422.
	_, err := normalizeOptions(map[string]any{"bogus": "x"}, []string{"description", "js"}, map[string]int{"show_name": 60}, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("unknown option key err = %v, want validation_failed", err)
	}
	// non-object (list) → 422.
	_, err = normalizeOptions([]any{"x"}, []string{"description"}, nil, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("list options err = %v, want validation_failed", err)
	}
	// empty object → empty.
	got, err := normalizeOptions(map[string]any{}, []string{"description"}, nil, langs)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty options = %v, %v", got, err)
	}
	// valid description + js.
	got, err = normalizeOptions(map[string]any{"description": "d", "js": "js"}, []string{"description", "js"}, nil, langs)
	if err != nil || got["description"] != "d" || got["js"] != "js" {
		t.Fatalf("valid options = %v, %v", got, err)
	}
	// over-long description (256) → 422.
	long := ""
	for i := 0; i < 256; i++ {
		long += "x"
	}
	_, err = normalizeOptions(map[string]any{"description": long}, []string{"description"}, nil, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("overlong description err = %v, want validation_failed", err)
	}
}

func TestNormalizeOptionsParseURLAndFlag(t *testing.T) {
	langs := LangPolicy{}
	keys := []string{"description", "tip", "target", "is_parse", "parse_url"}
	// target/parse_url for downloader.
	got, err := normalizeOptions(map[string]any{"target": 1, "is_parse": "1", "parse_url": "https://x.com"}, keys, nil, langs)
	if err != nil {
		t.Fatal(err)
	}
	if got["target"] != 1 || got["is_parse"] != 1 || got["parse_url"] != "https://x.com" {
		t.Fatalf("downloader options = %v", got)
	}
	// bad parse_url → 422.
	_, err = normalizeOptions(map[string]any{"parse_url": "//evil"}, keys, nil, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("protocol-relative parse_url err = %v, want validation_failed", err)
	}
}

func TestNormalizeI18nDefaultLangDropped(t *testing.T) {
	langs := LangPolicy{}
	fields := map[string]int{"show_name": 60, "description": 255, "tip": 255}
	got, err := normalizeOptions(map[string]any{
		"i18n": map[string]any{
			"zh-Hans": map[string]any{"show_name": "默认"},
			"en":      map[string]any{"show_name": "EN", "bogus": "x"}, // bogus subkey → 422
		},
	}, []string{"description", "js"}, fields, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("unknown i18n subkey err = %v, want validation_failed", err)
	}
	_ = got

	got, err = normalizeOptions(map[string]any{
		"i18n": map[string]any{
			"zh-Hans": map[string]any{"show_name": "默认"}, // default lang dropped
			"en":      map[string]any{"show_name": "EN"},
		},
	}, []string{"description", "js"}, fields, langs)
	if err != nil {
		t.Fatal(err)
	}
	i18n := got["i18n"].(I18n)
	if _, ok := i18n["zh-Hans"]; ok {
		t.Fatalf("default lang should be dropped, got %v", i18n)
	}
	if i18n["en"]["show_name"] != "EN" {
		t.Fatalf("en i18n = %v", i18n)
	}
	// non-allowed lang → 422.
	_, err = normalizeOptions(map[string]any{"i18n": map[string]any{"xx": map[string]any{"show_name": "x"}}}, []string{"description"}, fields, langs)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("non-allowed lang err = %v, want validation_failed", err)
	}
}

func TestTextValidation(t *testing.T) {
	// format char (U+202E RIGHT-TO-LEFT OVERRIDE) → 422.
	if !hasDisallowedChar("abc\u202E") {
		t.Fatal("hasDisallowedChar(U+202E) = false, want true")
	}
	// ZWJ / ZWNJ / soft hyphen are allowed.
	for _, r := range []rune{'\u200C', '\u200D', '\u00AD'} {
		if hasDisallowedChar(string(r)) {
			t.Fatalf("hasDisallowedChar(%U) = true, want false", r)
		}
	}
	if _, err := assertText("ok", 60); err != nil {
		t.Fatalf("assertText(ok) err = %v", err)
	}
	if _, err := assertText("\u202E", 60); Code(err) != CodeValidationFailed {
		t.Fatalf("assertText(format char) err = %v, want validation_failed", err)
	}
	if err := assertParseURL(""); err != nil {
		t.Fatalf("assertParseURL('') err = %v", err)
	}
	if err := assertParseURL("https://a.b/c"); err != nil {
		t.Fatalf("assertParseURL(https) err = %v", err)
	}
	if err := assertParseURL("//a.b"); Code(err) != CodeValidationFailed {
		t.Fatalf("assertParseURL(//a.b) err = %v, want validation_failed", err)
	}
	if err := assertParseURL("https://a.b\n"); Code(err) != CodeValidationFailed {
		t.Fatalf("assertParseURL(trailing nl) err = %v, want validation_failed", err)
	}
	// js 256KiB+1 → 422.
	big := make([]byte, maxJSLength+1)
	for i := range big {
		big[i] = 'a'
	}
	if _, err := assertJS(string(big)); Code(err) != CodeValidationFailed {
		t.Fatalf("assertJS(overlong) err = %v, want validation_failed", err)
	}
}
