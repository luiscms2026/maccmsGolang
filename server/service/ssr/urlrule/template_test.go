package urlrule

import "testing"

// TestBuildTemplateDefault mirrors the url_rule factory-template rendering.
func TestBuildTemplateDefault(t *testing.T) {
	tests := []struct {
		name     string
		template string
		params   Params
		want     string
	}{
		{"vod id", "/vod/{id}.html", Params{"id": 42}, "/vod/42.html"},
		{"type en", "/type/{en}.html", Params{"en": "drama"}, "/type/drama.html"},
		{"play triple", "/play/{id}/{sid}/{nid}.html", Params{"id": 7, "sid": 1, "nid": 2}, "/play/7/1/2.html"},
		{"year pad", "/film/{year}.html", Params{"year": 7}, "/film/0007.html"},
		{"month pad", "/film/{month}.html", Params{"month": 3}, "/film/03.html"},
		{"day pad", "/film/{day}.html", Params{"day": 5}, "/film/05.html"},
		{"alias hyphen", "/vod/{en}.html", Params{"en": "inception-2024_x"}, "/vod/inception-2024_x.html"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildTemplate(tt.template, tt.params)
			if err != nil {
				t.Fatalf("buildTemplate(%q): %v", tt.template, err)
			}
			if got != tt.want {
				t.Fatalf("buildTemplate(%q, %v) = %q, want %q", tt.template, tt.params, got, tt.want)
			}
		})
	}
}

// TestBuildTemplateOptionalTrailingPage pins §3.5: a bare trailing {page}
// segment is omitted for page 1 / missing, kept for page 2+.
func TestBuildTemplateOptionalTrailingPage(t *testing.T) {
	tpl := "/type/{en}/{page}"

	got, err := buildTemplate(tpl, Params{"en": "drama"})
	if err != nil {
		t.Fatalf("missing page: %v", err)
	}
	if got != "/type/drama" {
		t.Fatalf("missing page = %q, want /type/drama", got)
	}

	got, err = buildTemplate(tpl, Params{"en": "drama", "page": 1})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if got != "/type/drama" {
		t.Fatalf("page 1 = %q, want /type/drama", got)
	}

	got, err = buildTemplate(tpl, Params{"en": "drama", "page": 2})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if got != "/type/drama/2" {
		t.Fatalf("page 2 = %q, want /type/drama/2", got)
	}
}

// TestParseTemplateDefault pins reverse resolution for the factory templates.
func TestParseTemplateDefault(t *testing.T) {
	tests := []struct {
		name     string
		template string
		path     string
		want     Params
	}{
		{"vod id", "/vod/{id}.html", "/vod/42.html", Params{"id": int64(42)}},
		{"type en", "/type/{en}.html", "/type/drama.html", Params{"en": "drama"}},
		{"play triple", "/play/{id}/{sid}/{nid}.html", "/play/7/0/2.html", Params{"id": int64(7), "sid": int64(0), "nid": int64(2)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseTemplate(tt.template, tt.path)
			if !ok {
				t.Fatalf("parseTemplate(%q, %q) = miss, want match", tt.template, tt.path)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseTemplate(%q, %q) params = %v, want %v", tt.template, tt.path, got, tt.want)
			}
			for k, wantV := range tt.want {
				if got[k] != wantV {
					t.Fatalf("param %q = %#v, want %#v", k, got[k], wantV)
				}
			}
		})
	}
}

// TestParseTemplateOptionalTrailingPage pins §3.5 on the parse side: the short
// path re-adds page=1.
func TestParseTemplateOptionalTrailingPage(t *testing.T) {
	tpl := "/type/{en}/{page}"

	got, ok := parseTemplate(tpl, "/type/drama")
	if !ok {
		t.Fatalf("short path = miss")
	}
	if got["en"] != "drama" || got["page"] != int64(1) {
		t.Fatalf("short path params = %v, want en=drama page=1", got)
	}

	got, ok = parseTemplate(tpl, "/type/drama/3")
	if !ok {
		t.Fatalf("full path = miss")
	}
	if got["page"] != int64(3) {
		t.Fatalf("full path page = %v, want 3", got["page"])
	}
}

// TestParseTemplateLeadingZeroRejected pins the canonical-int discipline: a
// leading-zero id is not accepted (build never produces it).
func TestParseTemplateLeadingZeroRejected(t *testing.T) {
	if _, ok := parseTemplate("/vod/{id}.html", "/vod/042.html"); ok {
		t.Fatalf("leading-zero id accepted, want reject")
	}
}

// TestParseTemplateMiss pins the no-guess discipline: segment-count mismatch
// and literal mismatch both return a miss, never a partial result.
func TestParseTemplateMiss(t *testing.T) {
	cases := [][2]string{
		{"/vod/{id}.html", "/vod/42"},          // missing .html literal
		{"/vod/{id}.html", "/vod/42/extra"},    // extra segment
		{"/type/{en}.html", "/type/"},          // empty alias
		{"/type/{en}.html", "/type/../x.html"}, // path traversal
		{"/art/{id}.html", "/vod/42.html"},     // literal mismatch
	}
	for _, c := range cases {
		if _, ok := parseTemplate(c[0], c[1]); ok {
			t.Fatalf("parseTemplate(%q, %q) = match, want miss", c[0], c[1])
		}
	}
}

// TestIsValidTemplate pins the structural constraints (no .., //, ?, #, one
// placeholder per segment, no duplicates, no residual braces).
func TestIsValidTemplate(t *testing.T) {
	valid := []string{
		"/vod/{id}.html",
		"/type/{en}.html",
		"/play/{id}/{sid}/{nid}.html",
		"/{page}",
		"/a/b/{en}/c",
		"/vod/{id}/", // issue #534 trailing slash
	}
	for _, v := range valid {
		if !IsValidTemplate(v) {
			t.Errorf("IsValidTemplate(%q) = false, want true", v)
		}
	}

	invalid := []string{
		"", "vod/{id}", "/", "//vod", "/vod/..", "/vod/{id}?x=1", "/vod/{id}#f",
		"/vod/{id}{page}",   // two placeholders, no separator
		"/vod/{id}/{id}",    // duplicate placeholder
		"/vod/{unknown}",    // not in whitelist
		"/vod/{i{d}}",       // nested brace
		"/vod/1-{id}-{sid}", // multi-placeholder segment (out of scope)
	}
	for _, v := range invalid {
		if IsValidTemplate(v) {
			t.Errorf("IsValidTemplate(%q) = true, want false", v)
		}
	}
}

// TestIsValidAlias pins the alias character set.
func TestIsValidAlias(t *testing.T) {
	for _, v := range []string{"a", "abc123", "a-b_c", "Z9"} {
		if !IsValidAlias(v) {
			t.Errorf("IsValidAlias(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "a/b", "a.b", "a b", "中文", "a\x00b"} {
		if IsValidAlias(v) {
			t.Errorf("IsValidAlias(%q) = true, want false", v)
		}
	}
}
