package sources

import (
	"encoding/json"
	"reflect"
	"testing"
)

func normalizePlay(t *testing.T, raw string) ([]Source, error) {
	t.Helper()
	return NormalizeSourceList(json.RawMessage(raw), PlayURLSchemes)
}

func normalizeDown(t *testing.T, raw string) ([]Source, error) {
	t.Helper()
	return NormalizeSourceList(json.RawMessage(raw), DownURLSchemes)
}

// wantValidation asserts NormalizeSourceList rejects raw with validation_failed.
func wantValidation(t *testing.T, raw string) {
	t.Helper()
	_, err := normalizePlay(t, raw)
	if err == nil {
		t.Fatalf("NormalizeSourceList(%s) = nil, want validation_failed", raw)
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("NormalizeSourceList(%s) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

// sids returns the allocated SIDs of src in order.
func sids(src []Source) []int {
	out := make([]int, len(src))
	for i, s := range src {
		out[i] = s.SID
	}
	return out
}

// nids returns the allocated NIDs of src[i].URLs in order.
func nids(src []Source, i int) []int {
	out := make([]int, len(src[i].URLs))
	for j, u := range src[i].URLs {
		out[j] = u.NID
	}
	return out
}

func TestAllocateSequence(t *testing.T) {
	cases := []struct {
		name  string
		given []int
		max   int
		want  []int
	}{
		{"all default becomes 1..n", []int{0, 0, 0}, 255, []int{1, 2, 3}},
		{"all explicit preserved, not re-sorted", []int{5, 2, 9}, 255, []int{5, 2, 9}},
		{"explicit then defaults", []int{5, 0, 0}, 255, []int{5, 6, 7}},
		{"gap starts from max(explicit)+1", []int{1, 0, 3, 0}, 255, []int{1, 4, 3, 5}},
		{"regression: no renumber of explicit-only gap", []int{1, 3}, 255, []int{1, 3}},
		{"empty input", []int{}, 255, []int{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := AllocateSequence(c.given, c.max)
			if err != nil {
				t.Fatalf("AllocateSequence(%v) = %v, want nil", c.given, err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("AllocateSequence(%v) = %v, want %v", c.given, got, c.want)
			}
		})
	}

	t.Run("duplicate explicit value", func(t *testing.T) {
		_, err := AllocateSequence([]int{1, 1}, 255)
		if err == nil || ValidationCode(err) != CodeValidationFailed {
			t.Fatalf("AllocateSequence([1,1]) = %v, want validation_failed", err)
		}
	})

	t.Run("fill overflow", func(t *testing.T) {
		_, err := AllocateSequence([]int{255, 0}, 255)
		if err == nil || ValidationCode(err) != CodeValidationFailed {
			t.Fatalf("AllocateSequence([255,0]) = %v, want validation_failed", err)
		}
	})
}

func TestNormalizeSourceListAllDefault(t *testing.T) {
	src, err := normalizePlay(t, `[
		{"flag":"a","urls":[{"name":"a1","url":"https://a.example.com/1"},{"name":"a2","url":"https://a.example.com/2"}]},
		{"flag":"b","urls":[{"name":"b1","url":"https://b.example.com/1"}]}
	]`)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	if want := []int{1, 2}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sids = %v, want %v", sids(src), want)
	}
	if want := []int{1, 2}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("source 0 nids = %v, want %v", nids(src, 0), want)
	}
	if want := []int{1}; !reflect.DeepEqual(nids(src, 1), want) {
		t.Fatalf("source 1 nids = %v, want %v", nids(src, 1), want)
	}
}

func TestNormalizeSourceListPreservesGaps(t *testing.T) {
	// v11 F2-1 shape: migrated gap data (sid=1,3; source 1 has nid=1,2,4).
	src, err := normalizePlay(t, `[
		{"sid":1,"flag":"line-a","urls":[
			{"nid":1,"name":"第1集","url":"https://a.example.com/1"},
			{"nid":2,"name":"第2集","url":"https://a.example.com/2"},
			{"nid":4,"name":"第4集","url":"https://a.example.com/4"}]},
		{"sid":3,"flag":"line-c","urls":[]}
	]`)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	if want := []int{1, 3}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sids = %v, want %v", sids(src), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("source 0 nids = %v, want %v", nids(src, 0), want)
	}
}

func TestNormalizeSourceListMixedExplicitAndDefault(t *testing.T) {
	// v11 F2-3: sid=5 + two defaults → 5,6,7; nid=5 + two defaults → 5,6,7.
	src, err := normalizePlay(t, `[
		{"sid":5,"flag":"x","urls":[
			{"nid":5,"name":"e5","url":"https://x.example.com/5"},
			{"name":"e6","url":"https://x.example.com/6"},
			{"name":"e7","url":"https://x.example.com/7"}]},
		{"flag":"y","urls":[{"name":"f1","url":"https://y.example.com/1"}]},
		{"flag":"z","urls":[{"name":"g1","url":"https://z.example.com/1"}]}
	]`)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	if want := []int{5, 6, 7}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sids = %v, want %v", sids(src), want)
	}
	if want := []int{5, 6, 7}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("source 0 nids = %v, want %v", nids(src, 0), want)
	}
}

func TestNormalizeSourceListRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"sid duplicated", `[
			{"sid":1,"flag":"a","urls":[{"url":"https://a.example.com"}]},
			{"sid":1,"flag":"b","urls":[{"url":"https://b.example.com"}]}]`},
		{"nid duplicated in same source", `[
			{"flag":"a","urls":[{"nid":1,"url":"https://a/1"},{"nid":1,"url":"https://a/2"}]}]`},
		{"sid zero", `[{"sid":0,"flag":"a","urls":[{"url":"https://a"}]}]`},
		{"sid over max", `[{"sid":256,"flag":"a","urls":[{"url":"https://a"}]}]`},
		{"sid numeric string", `[{"sid":"1","flag":"a","urls":[{"url":"https://a"}]}]`},
		{"sid float", `[{"sid":1.0,"flag":"a","urls":[{"url":"https://a"}]}]`},
		{"nid zero", `[{"flag":"a","urls":[{"nid":0,"url":"https://a"}]}]`},
		{"nid over max", `[{"flag":"a","urls":[{"nid":65536,"url":"https://a"}]}]`},
		{"nid numeric string", `[{"flag":"a","urls":[{"nid":"1","url":"https://a"}]}]`},
		{"nid float", `[{"flag":"a","urls":[{"nid":1.5,"url":"https://a"}]}]`},
		{"sid fill overflow", `[
			{"sid":255,"flag":"a","urls":[{"url":"https://a"}]},
			{"flag":"b","urls":[{"url":"https://b"}]}]`},
		{"nid fill overflow", `[
			{"flag":"a","urls":[{"nid":65535,"url":"https://a/1"},{"url":"https://a/2"}]}]`},
		{"unknown source key", `[{"flag":"a","bogus":1,"urls":[{"url":"https://a"}]}]`},
		{"unknown url key", `[{"flag":"a","urls":[{"url":"https://a","bogus":1}]}]`},
		{"missing flag", `[{"urls":[{"url":"https://a"}]}]`},
		{"null flag", `[{"flag":null,"urls":[{"url":"https://a"}]}]`},
		{"non-string flag", `[{"flag":123,"urls":[{"url":"https://a"}]}]`},
		{"source entry is a list", `[[{"url":"https://a"}]]`},
		{"missing urls", `[{"flag":"a"}]`},
		{"urls not a list", `[{"flag":"a","urls":{"url":"https://a"}}]`},
		{"urls null", `[{"flag":"a","urls":null}]`},
		{"missing url", `[{"flag":"a","urls":[{"name":"a"}]}]`},
		{"null url", `[{"flag":"a","urls":[{"url":null}]}]`},
		{"empty url", `[{"flag":"a","urls":[{"url":""}]}]`},
		{"disallowed url scheme", `[{"flag":"a","urls":[{"url":"javascript:alert(1)"}]}]`},
		{"note with control char", `[{"flag":"a","note":"a\nb","urls":[{"url":"https://a"}]}]`},
		{"name with control char", `[{"flag":"a","urls":[{"name":"a\tb","url":"https://a"}]}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizeSourceListTooManySources(t *testing.T) {
	var b []byte
	b = append(b, '[')
	for i := 0; i < MaxSourcesPerList+1; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"flag":"a","urls":[{"url":"https://a.example.com"}]}`...)
	}
	b = append(b, ']')
	wantValidation(t, string(b))
}

func TestNormalizeSourceListCodeAndStringRules(t *testing.T) {
	// Pure-digit flag gets a trailing "_"; server/note/name are trimmed and
	// optional fields default to "".
	src, err := normalizePlay(t, `[{"flag":"123","server":"  srv  ","note":"  线路一  ","urls":[{"name":" 第1集 ","url":"https://a.example.com/1"}]}]`)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	if src[0].Flag != "123_" {
		t.Fatalf("flag = %q, want %q", src[0].Flag, "123_")
	}
	if src[0].Server != "srv" {
		t.Fatalf("server = %q, want %q", src[0].Server, "srv")
	}
	if src[0].Note != "线路一" {
		t.Fatalf("note = %q, want %q", src[0].Note, "线路一")
	}
	if src[0].URLs[0].Name != "第1集" {
		t.Fatalf("name = %q, want %q", src[0].URLs[0].Name, "第1集")
	}

	// Empty optional code stays empty (server absent here).
	src2, err := normalizePlay(t, `[{"flag":"a","urls":[{"url":"https://a"}]}]`)
	if err != nil {
		t.Fatalf("NormalizeSourceList = %v, want nil", err)
	}
	if src2[0].Server != "" || src2[0].Note != "" || src2[0].URLs[0].Name != "" {
		t.Fatalf("optional fields should default empty, got server=%q note=%q name=%q",
			src2[0].Server, src2[0].Note, src2[0].URLs[0].Name)
	}
}

func TestSortCanonicalOrder(t *testing.T) {
	src := []Source{
		{SID: 5, URLs: []URL{{NID: 3}, {NID: 1}, {NID: 2}}},
		{SID: 2, URLs: []URL{{NID: 1}}},
		{SID: 9, URLs: []URL{{NID: 2}, {NID: 1}}},
	}
	Sort(src)
	if want := []int{2, 5, 9}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sorted sids = %v, want %v", sids(src), want)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(nids(src, 1), want) {
		t.Fatalf("source 5 nids = %v, want %v", nids(src, 1), want)
	}
}

func TestTotalURLs(t *testing.T) {
	play := []Source{{URLs: make([]URL, 2)}, {URLs: make([]URL, 1)}}
	down := []Source{{URLs: make([]URL, 3)}}
	if got := TotalURLs(play, down); got != 6 {
		t.Fatalf("TotalURLs = %d, want 6", got)
	}
}

func TestIsAllowedScheme(t *testing.T) {
	play := []struct {
		raw  string
		want bool
	}{
		{"https://a.example.com/1", true},
		{"http://a.example.com", true},
		{"rtmp://live.example.com/stream", true},
		{"rtsp://live.example.com/stream", true},
		{"//host/path", true},   // protocol-relative
		{"relative/path", true}, // no scheme at all
		{"ftp://a.example.com/f", false},
		{"magnet:?xt=urn:btih:abc", false},
		{"ed2k://|file|x|1|abc|/", false},
		{"javascript:alert(1)", false},
		{"javascript&#58;alert(1)", false},
		{"javascript&#x3a;alert(1)", false},
		{"javascript&#58alert(1)", false},  // semicolon-less decimal
		{"javascript&#x3aalert(1)", false}, // semicolon-less hex (html pkg misparses)
		{"javascript%3Aalert(1)", false},
		{"javascript：alert(1)", false},  // full-width colon
		{" javascript:alert(1)", false}, // leading whitespace
	}
	for _, c := range play {
		if got := IsAllowedScheme(c.raw, PlayURLSchemes); got != c.want {
			t.Errorf("IsAllowedScheme(%q, play) = %v, want %v", c.raw, got, c.want)
		}
	}

	down := []struct {
		raw  string
		want bool
	}{
		{"ftp://a.example.com/f", true},
		{"magnet:?xt=urn:btih:abc", true},
		{"ed2k://|file|x|1|abc|/", true},
		{"thunder://QUFodHRw", true},
		{"rtmp://live.example.com/stream", false}, // rtmp not allowed for down
		{"javascript:alert(1)", false},
	}
	for _, c := range down {
		if got := IsAllowedScheme(c.raw, DownURLSchemes); got != c.want {
			t.Errorf("IsAllowedScheme(%q, down) = %v, want %v", c.raw, got, c.want)
		}
	}
}

func TestDownSourceSchemeValidation(t *testing.T) {
	// down_sources accept ftp/magnet; play_sources must reject them via
	// NormalizeSourceList with the down whitelist.
	if _, err := normalizeDown(t, `[{"flag":"a","urls":[{"url":"magnet:?xt=urn:btih:abc"}]}]`); err != nil {
		t.Fatalf("down magnet should be accepted, got %v", err)
	}
	wantValidation(t, `[{"flag":"a","urls":[{"url":"magnet:?xt=urn:btih:abc"}]}]`)
}

func TestStrictJSONIntInRange(t *testing.T) {
	cases := []struct {
		raw  string
		want int
		ok   bool
	}{
		{`1`, 1, true},
		{`255`, 255, true},
		{`0`, 0, false},
		{`256`, 0, false},
		{`"1"`, 0, false},
		{`1.0`, 0, false},
		{`1.5`, 0, false},
		{`1e2`, 0, false},
		{`-1`, 0, false},
		{`null`, 0, false},
		{`true`, 0, false},
		{``, 0, false},
	}
	for _, c := range cases {
		got, ok := strictJSONIntInRange(json.RawMessage(c.raw), 1, 255)
		if ok != c.ok || got != c.want {
			t.Errorf("strictJSONIntInRange(%s, 1, 255) = (%d, %v), want (%d, %v)", c.raw, got, ok, c.want, c.ok)
		}
	}
}
