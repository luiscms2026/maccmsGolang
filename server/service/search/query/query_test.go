package query

import (
	"reflect"
	"testing"
)

// normalize is the test helper for the default configuration.
func normalize(t *testing.T, raw map[string]string) (List, error) {
	t.Helper()
	return NormalizeList(raw, ListOptions{})
}

// wantValidation asserts NormalizeList rejects raw with validation_failed.
func wantValidation(t *testing.T, raw map[string]string) {
	t.Helper()
	_, err := normalize(t, raw)
	if err == nil {
		t.Fatalf("NormalizeList(%v) = nil, want validation_failed", raw)
	}
	if got := Code(err); got != CodeValidationFailed {
		t.Fatalf("NormalizeList(%v) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

func TestNormalizeListDefaults(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "hello"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	want := List{
		Wd:      "hello",
		Modules: Modules,
		Page:    PageDefault,
		PerPage: PerPageDefault,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeList = %+v, want %+v", got, want)
	}
}

func TestNormalizeListSingleModule(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "x", "module": "manga"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if want := []string{"manga"}; !reflect.DeepEqual(got.Modules, want) {
		t.Fatalf("Modules = %v, want %v", got.Modules, want)
	}
}

func TestNormalizeListAllModulesOrder(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "x", "module": "all"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if want := []string{"vod", "art", "manga", "topic", "actor", "role", "website"}; !reflect.DeepEqual(got.Modules, want) {
		t.Fatalf("Modules = %v, want %v", got.Modules, want)
	}
}

func TestNormalizeListKeywordTruncation(t *testing.T) {
	// 51 ASCII chars truncated to 50.
	long := "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxy" // 51
	got, err := normalize(t, map[string]string{"wd": long})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if got.Wd != long[:50] {
		t.Fatalf("Wd = %q, want %q", got.Wd, long[:50])
	}

	// Multibyte: 51 Chinese runes truncated to 50 runes (not bytes).
	runes := make([]rune, 51)
	for i := range runes {
		runes[i] = '搜'
	}
	in := string(runes)
	got, err = normalize(t, map[string]string{"wd": in})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if want := string(runes[:50]); got.Wd != want {
		t.Fatalf("Wd rune count = %d, want 50", len([]rune(got.Wd)))
	}

	// Custom max_length override.
	got, err = NormalizeList(map[string]string{"wd": "abcdefgh"}, ListOptions{MaxKeywordLength: 3})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if got.Wd != "abc" {
		t.Fatalf("Wd = %q, want %q", got.Wd, "abc")
	}
}

func TestNormalizeListKeywordTrim(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": " \t\n\r\x00\x0B  keyword  "})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if got.Wd != "keyword" {
		t.Fatalf("Wd = %q, want %q", got.Wd, "keyword")
	}
}

func TestNormalizeListPaginationBounds(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "x", "page": "7", "per_page": "50"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if got.Page != 7 || got.PerPage != 50 {
		t.Fatalf("Page=%d PerPage=%d, want 7/50", got.Page, got.PerPage)
	}

	// Boundary values are accepted.
	got, err = normalize(t, map[string]string{"wd": "x", "page": "1000000000", "per_page": "100"})
	if err != nil {
		t.Fatalf("boundary NormalizeList = %v, want nil", err)
	}
	if got.Page != PageMax || got.PerPage != PerPageMax {
		t.Fatalf("boundary = %d/%d, want %d/%d", got.Page, got.PerPage, PageMax, PerPageMax)
	}
}

func TestNormalizeListRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  map[string]string
	}{
		{"unknown key", map[string]string{"wd": "x", "bogus": "1"}},
		{"unknown key with allowed keys", map[string]string{"wd": "x", "page": "2", "foo": "bar"}},
		{"empty wd", map[string]string{"wd": ""}},
		{"missing wd", map[string]string{"module": "vod"}},
		{"whitespace-only wd", map[string]string{"wd": "   \t\n"}},
		{"module invalid", map[string]string{"wd": "x", "module": "foo"}},
		{"module empty string", map[string]string{"wd": "x", "module": ""}},
		{"page zero", map[string]string{"wd": "x", "page": "0"}},
		{"page negative", map[string]string{"wd": "x", "page": "-1"}},
		{"page over max", map[string]string{"wd": "x", "page": "1000000001"}},
		{"page not integer", map[string]string{"wd": "x", "page": "abc"}},
		{"page empty string", map[string]string{"wd": "x", "page": ""}},
		{"page float", map[string]string{"wd": "x", "page": "1.5"}},
		{"page exponent", map[string]string{"wd": "x", "page": "1e2"}},
		{"per_page zero", map[string]string{"wd": "x", "per_page": "0"}},
		{"per_page over max", map[string]string{"wd": "x", "per_page": "101"}},
		{"per_page empty string", map[string]string{"wd": "x", "per_page": ""}},
		{"per_page not integer", map[string]string{"wd": "x", "per_page": "ten"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizeListLangPassthrough(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "x", "lang": "zh-Hans"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	if got.Lang != "zh-Hans" {
		t.Fatalf("Lang = %q, want %q", got.Lang, "zh-Hans")
	}
}

func TestModuleExpansionIsCopied(t *testing.T) {
	got, err := normalize(t, map[string]string{"wd": "x", "module": "all"})
	if err != nil {
		t.Fatalf("NormalizeList = %v, want nil", err)
	}
	// Mutating the returned slice must not corrupt the package-level Modules.
	got.Modules[0] = "corrupted"
	if Modules[0] != "vod" {
		t.Fatalf("Modules[0] = %q after mutation, want %q", Modules[0], "vod")
	}
}
