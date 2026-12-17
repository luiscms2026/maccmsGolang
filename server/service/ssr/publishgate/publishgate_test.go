package publishgate

import (
	"fmt"
	"testing"
)

// TestMatchRoute covers the gate route table: the three exact matches, the
// group id validation, and the no-:lang-variant / no-trailing-slash rules.
func TestMatchRoute(t *testing.T) {
	cases := []struct {
		path string
		kind string
		id   string
		ok   bool
	}{
		{"/site-publish/enter", RouteEnter, "", true},
		{"/lang/switch", RouteSwitch, "", true},
		{"/site-publish/group/group-a", RouteGroup, "group-a", true},
		{"/site-publish/group/a_b-c1", RouteGroup, "a_b-c1", true},
		{"/site-publish/group/UPPER", "", "", false},
		{"/site-publish/group/a/b", "", "", false},
		{"/site-publish/group/", "", "", false},
		{"/site-publish/group", "", "", false},
		{"/site-publish/enter/", "", "", false},
		{"/zh-Hans/site-publish/enter", "", "", false}, // no :lang variant
		{"/", "", "", false},
		{"/vod/1.html", "", "", false},
	}
	for _, c := range cases {
		kind, id, ok := MatchRoute(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("MatchRoute(%q) = (%q,%q,%v), want (%q,%q,%v)", c.path, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

// TestSanitizeURL covers PublishGate::sanitizeUrl's allow/deny table, including
// the v11 hardening that rejects protocol-relative "//host" and "/\host".
func TestSanitizeURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://a.example", "https://a.example"},
		{"HTTP://A.EXAMPLE", "HTTP://A.EXAMPLE"},
		{"http://a.example/x", "http://a.example/x"},
		{"/mirror", "/mirror"},
		{"./x", "./x"},
		{"javascript:alert(1)", ""},
		{"JavaScript:alert(1)", ""},
		{"data:text/html,x", ""},
		{"//evil.example", ""},
		{"/\\evil", ""},
		{"relative", ""},
		{"", ""},
		{"  https://a.example  ", "https://a.example"},
	}
	for _, c := range cases {
		if got := SanitizeURL(c.in); got != c.want {
			t.Errorf("SanitizeURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestParseGroups covers PublishGate::parseGroups structure rules: id regex,
// title length, hint truncation, url sanitization, and the 20-group cap.
func TestParseGroups(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		raw := `[
			{"id":"a","title":"主站","hint":"","urls":["https://a.example","/mirror","javascript:x"]},
			{"id":"b","title":"备站","hint":"长提示","urls":["/b"]}
		]`
		gs := ParseGroups(raw)
		if len(gs) != 2 {
			t.Fatalf("groups = %d, want 2", len(gs))
		}
		if gs[0].ID != "a" || gs[0].Title != "主站" || len(gs[0].URLs) != 2 {
			t.Fatalf("gs[0] = %+v", gs[0])
		}
		if gs[0].URLs[0] != "https://a.example" || gs[0].URLs[1] != "/mirror" {
			t.Fatalf("gs[0].URLs = %v, want javascript: dropped", gs[0].URLs)
		}
	})

	t.Run("invalid_rows_dropped", func(t *testing.T) {
		raw := `[
			{"id":"UPPER","title":"x","urls":["/a"]},
			{"id":"ok","title":"","urls":["/a"]},
			{"id":"ok2","title":"t","urls":[]},
			{"id":"ok3","title":"t","urls":["javascript:x"]}
		]`
		if gs := ParseGroups(raw); len(gs) != 0 {
			t.Fatalf("groups = %+v, want all dropped", gs)
		}
	})

	t.Run("hint_truncated_to_500_runes", func(t *testing.T) {
		long := make([]byte, 0, 600)
		for i := 0; i < 600; i++ {
			long = append(long, 'x')
		}
		raw := `[{"id":"g","title":"t","hint":"` + string(long) + `","urls":["/a"]}]`
		gs := ParseGroups(raw)
		if len(gs) != 1 {
			t.Fatalf("groups = %d, want 1", len(gs))
		}
		if got := len([]rune(gs[0].Hint)); got != groupHintMax {
			t.Fatalf("hint runes = %d, want %d", got, groupHintMax)
		}
	})

	t.Run("not_json", func(t *testing.T) {
		if gs := ParseGroups("not json"); gs != nil {
			t.Fatalf("ParseGroups(not json) = %+v, want nil", gs)
		}
	})

	t.Run("cap_20", func(t *testing.T) {
		raw := "["
		for i := 0; i < 25; i++ {
			if i > 0 {
				raw += ","
			}
			raw += `{"id":"g` + fmt.Sprintf("%02d", i) + `","title":"t","urls":["/a"]}`
		}
		raw += "]"
		if gs := ParseGroups(raw); len(gs) != groupMax {
			t.Fatalf("groups = %d, want cap %d", len(gs), groupMax)
		}
	})
}

// TestParseLinks covers PublishGate::parseLinks: name|url lines, at most 10,
// malformed lines skipped.
func TestParseLinks(t *testing.T) {
	raw := "主站|https://a.example\r\nbad-line\r\n备站|/mirror\nno-sep\nempty|\n|x"
	links := ParseLinks(raw)
	if len(links) != 2 {
		t.Fatalf("links = %+v, want 2", links)
	}
	if links[0].Name != "主站" || links[0].URL != "https://a.example" {
		t.Fatalf("links[0] = %+v", links[0])
	}
	if links[1].Name != "备站" || links[1].URL != "/mirror" {
		t.Fatalf("links[1] = %+v", links[1])
	}
}

// TestIsFrontDoor covers PublishGate::isFrontDoor's page/ajax and block-key
// gates.
func TestIsFrontDoor(t *testing.T) {
	cases := []struct {
		name  string
		query map[string][]string
		want  bool
	}{
		{"empty", map[string][]string{}, true},
		{"page1", map[string][]string{"page": {"1"}}, true},
		{"page2", map[string][]string{"page": {"2"}}, false},
		{"ajax1", map[string][]string{"ajax": {"1"}}, false},
		{"tid_nonzero", map[string][]string{"tid": {"5"}}, false},
		{"tid_zero", map[string][]string{"tid": {"0"}}, true},
		{"wd", map[string][]string{"wd": {"x"}}, false},
		{"wd_empty", map[string][]string{"wd": {""}}, true},
		{"tab_ignored", map[string][]string{"tab": {"hits"}}, true},
	}
	for _, c := range cases {
		if got := IsFrontDoor(c.query); got != c.want {
			t.Errorf("IsFrontDoor(%v) = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestSwitchBackAndLocation covers Index::switchLang's back sanitization and
// location assembly.
func TestSwitchBackAndLocation(t *testing.T) {
	enabled := []string{"zh-Hans", "en"}

	cases := []struct {
		back string
		want string
	}{
		{"", "/"},
		{"/vod/1.html", "/vod/1.html"},
		{"/en/vod/1.html", "/vod/1.html"},
		{"/en", "/"},
		{"/zh-Hans", "/"},
		{"//evil", "/"},
		{"/\\evil", "/"},
		{"https://a.example", "/"},
		{"relative", "/"},
	}
	for _, c := range cases {
		if got := switchBack(c.back, enabled); got != c.want {
			t.Errorf("switchBack(%q) = %q, want %q", c.back, got, c.want)
		}
	}

	locCases := []struct {
		target, def, back, want string
	}{
		{"zh-Hans", "zh-Hans", "/", "/"},
		{"zh-Hans", "zh-Hans", "/vod/1.html", "/vod/1.html"},
		{"en", "zh-Hans", "/", "/en/"},
		{"en", "zh-Hans", "/vod/1.html", "/en/vod/1.html"},
	}
	for _, c := range locCases {
		if got := switchLocation(c.target, c.def, c.back); got != c.want {
			t.Errorf("switchLocation(%q,%q,%q) = %q, want %q", c.target, c.def, c.back, got, c.want)
		}
	}
}

// TestPhpInt covers the PHP (int) cast mirror for the front-door keys.
func TestPhpInt(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"0", 0}, {"1", 1}, {"2", 2}, {"-1", -1},
		{"abc", 0}, {"", 0}, {"1abc", 1}, {" 42", 42}, {"+7", 7},
	}
	for _, c := range cases {
		if got := phpInt(c.in); got != c.want {
			t.Errorf("phpInt(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

// TestResolveLanguageDisabledOrUnknownIs404 ensures a segment that is not an
// enabled content language is never routed — both a recognized-but-disabled
// language (fr/pt) and a non-language segment (vod/zh) are 404, so a content
// id like "vod" can never be misread as a language prefix.
func TestResolveLanguageDisabledOrUnknownIs404(t *testing.T) {
	cfg := LanguageConfig{Default: "zh-Hans", Enabled: []string{"zh-Hans", "en"}}
	for _, lang := range []string{"fr", "pt", "vod", "zh"} {
		if _, err := ResolveLanguage(lang, cfg); err != ErrNotFound {
			t.Errorf("ResolveLanguage(%q) err = %v, want not_found", lang, err)
		}
	}
}
