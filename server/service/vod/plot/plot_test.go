package plot

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func normalizePlots(t *testing.T, raw string) ([]Plot, error) {
	t.Helper()
	return NormalizePlotList(json.RawMessage(raw))
}

// wantValidation asserts NormalizePlotList rejects raw with validation_failed.
func wantValidation(t *testing.T, raw string) {
	t.Helper()
	_, err := normalizePlots(t, raw)
	if err == nil {
		t.Fatalf("NormalizePlotList(%s) = nil, want validation_failed", raw)
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("NormalizePlotList(%s) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

func nids(plots []Plot) []int {
	out := make([]int, len(plots))
	for i, p := range plots {
		out[i] = p.NID
	}
	return out
}

func TestNormalizePlotListSequentialNID(t *testing.T) {
	plots, err := normalizePlots(t, `[
		{"name":"第一集","detail":"主角登场。"},
		{"name":"第二集","detail":"风波再起。"}
	]`)
	if err != nil {
		t.Fatalf("NormalizePlotList = %v, want nil", err)
	}
	if want := []int{1, 2}; !reflect.DeepEqual(nids(plots), want) {
		t.Fatalf("nids = %v, want %v", nids(plots), want)
	}
	if plots[0].Name != "第一集" || plots[1].Name != "第二集" {
		t.Fatalf("names = %q, %q", plots[0].Name, plots[1].Name)
	}
	if plots[0].Detail != "主角登场。" || plots[1].Detail != "风波再起。" {
		t.Fatalf("details = %q, %q", plots[0].Detail, plots[1].Detail)
	}
	if !HasPlot(plots) {
		t.Fatal("HasPlot = false, want true")
	}
}

func TestNormalizePlotListEmptyAndDefaults(t *testing.T) {
	// Empty list is valid and yields no plots (v11 has_plot then becomes 0).
	plots, err := normalizePlots(t, `[]`)
	if err != nil {
		t.Fatalf("NormalizePlotList([]) = %v, want nil", err)
	}
	if len(plots) != 0 {
		t.Fatalf("len = %d, want 0", len(plots))
	}
	if HasPlot(plots) {
		t.Fatal("HasPlot([]) = true, want false")
	}

	// v11 decodes JSON into PHP arrays: an empty object and [] both become
	// [], so a top-level {} is a valid empty plots list.
	plots, err = normalizePlots(t, `{}`)
	if err != nil {
		t.Fatalf("NormalizePlotList({}) = %v, want nil", err)
	}
	if len(plots) != 0 || HasPlot(plots) {
		t.Fatalf("NormalizePlotList({}) = %v, want empty", plots)
	}

	// Absent name/detail default to "" for a non-empty entry object.
	plots, err = normalizePlots(t, `[{"detail":"正文"}]`)
	if err != nil {
		t.Fatalf("NormalizePlotList([{detail}]) = %v, want nil", err)
	}
	if plots[0].Name != "" || plots[0].Detail != "正文" {
		t.Fatalf("defaults = %q, %q; want \"\", \"正文\"", plots[0].Name, plots[0].Detail)
	}
	if plots[0].NID != 1 {
		t.Fatalf("nid = %d, want 1", plots[0].NID)
	}
}

func TestNormalizePlotListTrimsNameNotDetail(t *testing.T) {
	plots, err := normalizePlots(t, `[{"name":"  第一集  ","detail":"  正文  "}]`)
	if err != nil {
		t.Fatalf("NormalizePlotList = %v, want nil", err)
	}
	if plots[0].Name != "第一集" {
		t.Fatalf("name = %q, want %q (trimmed)", plots[0].Name, "第一集")
	}
	if plots[0].Detail != "  正文  " {
		t.Fatalf("detail = %q, want %q (verbatim)", plots[0].Detail, "  正文  ")
	}
}

func TestNormalizePlotListPHPTrimSemantics(t *testing.T) {
	// PHP trim() only strips its default ASCII charlist (space, \t, \n, \r,
	// NUL, \v). Form feed is not trimmed, so it survives and FormatCharGuard
	// rejects the name (Go's strings.TrimSpace would have wrongly stripped it).
	wantValidation(t, `[{"name":"\fabc\f"}]`)

	// NUL is in PHP's trim charlist, so surrounding NULs are removed before
	// FormatCharGuard and the name is accepted.
	plots, err := normalizePlots(t, `[{"name":"\u0000abc\u0000"}]`)
	if err != nil {
		t.Fatalf("NormalizePlotList(NUL-wrapped name) = %v, want nil", err)
	}
	if plots[0].Name != "abc" {
		t.Fatalf("name = %q, want %q", plots[0].Name, "abc")
	}

	// U+3000 is not in PHP's trim charlist and is allowed, so it is kept.
	plots, err = normalizePlots(t, `[{"name":"\u3000第一集\u3000"}]`)
	if err != nil {
		t.Fatalf("NormalizePlotList(U+3000 name) = %v, want nil", err)
	}
	if plots[0].Name != "\u3000第一集\u3000" {
		t.Fatalf("name = %q, want U+3000 preserved", plots[0].Name)
	}
}

func TestNormalizePlotListRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"top-level null", `null`},
		{"top-level non-empty object", `{"name":"a"}`},
		{"top-level scalar", `"x"`},
		{"top-level number", `123`},
		{"entry is a list", `[[]]`},
		{"entry is empty object", `[{}]`},
		{"entry is null", `[null]`},
		{"entry is scalar", `["x"]`},
		{"entry is number", `[1]`},
		{"unknown key nid", `[{"name":"a","nid":1}]`},
		{"unknown key bogus", `[{"name":"a","bogus":1}]`},
		{"name null", `[{"name":null}]`},
		{"name non-string", `[{"name":123}]`},
		{"name with control char", `[{"name":"a\nb"}]`},
		{"name with zero-width space", `[{"name":"a\u200bb"}]`},
		{"detail null", `[{"detail":null}]`},
		{"detail non-string", `[{"detail":123}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizePlotListNameRuneLimit(t *testing.T) {
	// 255 CJK runes (3 bytes each) must be accepted: the cap is runes, not
	// bytes (v11 mb_strlen).
	ok := strings.Repeat("集", MaxNameRunes)
	raw, _ := json.Marshal([]map[string]string{{"name": ok}})
	if _, err := NormalizePlotList(raw); err != nil {
		t.Fatalf("name of %d runes = %v, want nil", MaxNameRunes, err)
	}

	// 256 runes is one over the cap.
	over := strings.Repeat("集", MaxNameRunes+1)
	raw, _ = json.Marshal([]map[string]string{{"name": over}})
	wantValidation(t, string(raw))
}

func TestNormalizePlotListNameAllowedFormatChars(t *testing.T) {
	// ZWNJ (U+200C) and soft hyphen (U+00AD) are allowed by FormatCharGuard.
	plots, err := normalizePlots(t, `[{"name":"a\u200cb\u00adc"}]`)
	if err != nil {
		t.Fatalf("NormalizePlotList = %v, want nil", err)
	}
	if plots[0].Name != "a\u200cb\u00adc" {
		t.Fatalf("name = %q, want unchanged", plots[0].Name)
	}
}

func TestNormalizePlotListDetailByteLimit(t *testing.T) {
	// detail is capped by byte length (v11 strlen), not rune count.
	exact := strings.Repeat("a", MaxDetailBytes)
	raw, _ := json.Marshal([]map[string]string{{"detail": exact}})
	if _, err := NormalizePlotList(raw); err != nil {
		t.Fatalf("detail of exactly MaxDetailBytes bytes = %v, want nil", err)
	}

	over := strings.Repeat("a", MaxDetailBytes+1)
	raw, _ = json.Marshal([]map[string]string{{"detail": over}})
	wantValidation(t, string(raw))
}

func TestNormalizePlotListTooManyPlots(t *testing.T) {
	var b []byte
	b = append(b, '[')
	for i := 0; i < MaxPlots+1; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"name":"x"}`...)
	}
	b = append(b, ']')
	wantValidation(t, string(b))
}

func TestSortCanonicalOrder(t *testing.T) {
	plots := []Plot{
		{NID: 3, Name: "c"},
		{NID: 1, Name: "a"},
		{NID: 2, Name: "b"},
	}
	Sort(plots)
	if want := []int{1, 2, 3}; !reflect.DeepEqual(nids(plots), want) {
		t.Fatalf("sorted nids = %v, want %v", nids(plots), want)
	}
	if plots[0].Name != "a" || plots[1].Name != "b" || plots[2].Name != "c" {
		t.Fatalf("sorted names = %q, %q, %q", plots[0].Name, plots[1].Name, plots[2].Name)
	}
}

func TestValidationCode(t *testing.T) {
	if got := ValidationCode(&ValidationError{Code: CodeValidationFailed}); got != CodeValidationFailed {
		t.Fatalf("ValidationCode = %q, want %q", got, CodeValidationFailed)
	}
	if got := ValidationCode(nil); got != "" {
		t.Fatalf("ValidationCode(nil) = %q, want empty", got)
	}
}
