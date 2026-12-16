package playerconfig

import (
	"reflect"
	"testing"
)

func TestNormalizeCode(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"plain", "dplayer", "dplayer", false},
		{"trims whitespace", "  dplayer \t", "dplayer", false},
		{"pure digits append underscore", "123", "123_", false},
		{"leading-zero digits also append underscore", "0123", "0123_", false},
		{"already underscored digits unchanged", "123_", "123_", false},
		{"empty", "", "", true},
		{"too long (31)", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "", true},
		{"contains dot", "ab.cd", "", true},
		{"contains slash", "ab/cd", "", true},
		{"non ascii", "中文", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeCode(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("normalizeCode(%q) = %q, want error", c.in, got)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("normalizeCode(%q) = %q, %v; want %q", c.in, got, err, c.want)
			}
		})
	}
}

func TestNormalizePathCode404(t *testing.T) {
	if _, err := normalizePathCode("ab.cd"); Code(err) != CodeNotFound {
		t.Fatalf("normalizePathCode(ab.cd) err = %v, want not_found", err)
	}
	if _, err := normalizePathCode("123"); err != nil {
		t.Fatalf("normalizePathCode(123) err = %v, want nil (→ 123_)", err)
	}
}

func TestNormalizeCodesDedupCaseInsensitive(t *testing.T) {
	got, err := normalizeCodes([]string{"a", "A", "123", "b"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a", "123_", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeCodes = %v, want %v", got, want)
	}
	// empty list / empty element → 422.
	if _, err := normalizeCodes(nil); Code(err) != CodeValidationFailed {
		t.Fatalf("normalizeCodes(nil) err = %v, want validation_failed", err)
	}
	if _, err := normalizeCodes([]string{"a", ""}); Code(err) != CodeValidationFailed {
		t.Fatalf("normalizeCodes(empty elem) err = %v, want validation_failed", err)
	}
}

func TestAssertCodeUnchanged(t *testing.T) {
	// absent code key → ok.
	if err := assertCodeUnchanged("dplayer", map[string]any{"name": "x"}); err != nil {
		t.Fatalf("absent code err = %v", err)
	}
	// same code (case-insensitive) → ok.
	if err := assertCodeUnchanged("dplayer", map[string]any{"code": "DPLAYER"}); err != nil {
		t.Fatalf("case-insensitive same code err = %v", err)
	}
	// digit normalization: path "123_" vs submitted "123".
	if err := assertCodeUnchanged("123_", map[string]any{"code": "123"}); err != nil {
		t.Fatalf("digit-normalized code err = %v", err)
	}
	// different code → 422.
	if err := assertCodeUnchanged("dplayer", map[string]any{"code": "other"}); Code(err) != CodeValidationFailed {
		t.Fatalf("different code err = %v, want validation_failed", err)
	}
	// non-string code → 422.
	if err := assertCodeUnchanged("dplayer", map[string]any{"code": 5}); Code(err) != CodeValidationFailed {
		t.Fatalf("non-string code err = %v, want validation_failed", err)
	}
}

func TestStrictUintAndFlag(t *testing.T) {
	cases := []struct {
		in   any
		want int
		ok   bool
	}{
		{int(3), 3, true},
		{float64(3), 3, true},
		{float64(3.5), 0, false},
		{"3", 3, true},
		{"03", 0, false}, // leading zero rejected
		{"0", 0, true},
		{"-1", 0, false},
		{"1.5", 0, false},
		{true, 0, false},
	}
	for _, c := range cases {
		got, ok := strictUint(c.in)
		if got != c.want || ok != c.ok {
			t.Fatalf("strictUint(%v) = (%d,%v), want (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}

	flagCases := []struct {
		in   any
		want int
		ok   bool
	}{
		{0, 0, true},
		{1, 1, true},
		{float64(1), 1, true},
		{"0", 0, true},
		{"1", 1, true},
		{2, 0, false},
		{"2", 0, false},
		{nil, 0, false},
	}
	for _, c := range flagCases {
		got, err := assertFlag(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Fatalf("assertFlag(%v) = (%d,%v), want (%d,%v)", c.in, got, err, c.want, c.ok)
		}
	}
}
