package download

import (
	"encoding/json"
	"reflect"
	"testing"
)

func normalize(t *testing.T, raw string) ([]Source, error) {
	t.Helper()
	return Normalize(json.RawMessage(raw))
}

// wantValidation asserts Normalize rejects raw with validation_failed.
func wantValidation(t *testing.T, raw string) {
	t.Helper()
	_, err := normalize(t, raw)
	if err == nil {
		t.Fatalf("Normalize(%s) = nil, want validation_failed", raw)
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("Normalize(%s) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

func sids(src []Source) []int {
	out := make([]int, len(src))
	for i, s := range src {
		out[i] = s.SID
	}
	return out
}

func nids(src []Source, i int) []int {
	out := make([]int, len(src[i].URLs))
	for j, u := range src[i].URLs {
		out[j] = u.NID
	}
	return out
}

func TestNormalizeAllocatesAndPreservesGaps(t *testing.T) {
	// v11 F2-1 shape for down_sources: migrated gap data (sid=1,3; source 1
	// has nid=1,2,4). The facade must keep the gaps, not renumber them.
	src, err := normalize(t, `[
		{"sid":1,"flag":"http","note":"HTTP下载","urls":[
			{"nid":1,"name":"第1集","url":"https://a.example.com/1"},
			{"nid":2,"name":"第2集","url":"https://a.example.com/2"},
			{"nid":4,"name":"第4集","url":"https://a.example.com/4"}]},
		{"sid":3,"flag":"magnet","urls":[
			{"name":"全片","url":"magnet:?xt=urn:btih:abc"}]}
	]`)
	if err != nil {
		t.Fatalf("Normalize = %v, want nil", err)
	}
	if want := []int{1, 3}; !reflect.DeepEqual(sids(src), want) {
		t.Fatalf("sids = %v, want %v", sids(src), want)
	}
	if want := []int{1, 2, 4}; !reflect.DeepEqual(nids(src, 0), want) {
		t.Fatalf("source 0 nids = %v, want %v", nids(src, 0), want)
	}
}

func TestNormalizeDownloadSchemeWhitelist(t *testing.T) {
	// The download whitelist accepts ftp/magnet/ed2k/thunder and rejects the
	// play-only rtmp scheme. Each case runs through the download facade, not
	// the generic engine, to prove the whitelist is wired here.
	accepted := []struct {
		name string
		url  string
	}{
		{"http", "http://a.example.com/f"},
		{"https", "https://a.example.com/f"},
		{"ftp", "ftp://a.example.com/f"},
		{"magnet", "magnet:?xt=urn:btih:abc"},
		{"ed2k", "ed2k://|file|x|1|abc|/"},
		{"thunder", "thunder://QUFodHRw"},
		{"no scheme", "//host/path"},
		{"relative", "relative/path"},
	}
	for _, c := range accepted {
		t.Run(c.name, func(t *testing.T) {
			src, err := normalize(t, `[{"flag":"a","urls":[{"url":"`+c.url+`"}]}]`)
			if err != nil {
				t.Fatalf("Normalize url=%q = %v, want nil", c.url, err)
			}
			if src[0].URLs[0].URL != c.url {
				t.Fatalf("url stored = %q, want %q (raw value must be kept)", src[0].URLs[0].URL, c.url)
			}
		})
	}

	rejected := []struct {
		name string
		url  string
	}{
		{"rtmp is play-only", "rtmp://live.example.com/stream"},
		{"javascript", "javascript:alert(1)"},
		{"javascript html entity", "javascript&#58;alert(1)"},
		{"javascript percent", "javascript%3Aalert(1)"},
		{"data", "data:text/html,x"},
	}
	for _, c := range rejected {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, `[{"flag":"a","urls":[{"url":"`+c.url+`"}]}]`)
		})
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

func TestNormalizeRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"sid duplicated", `[
			{"sid":1,"flag":"a","urls":[{"url":"https://a.example.com"}]},
			{"sid":1,"flag":"b","urls":[{"url":"https://b.example.com"}]}]`},
		{"nid duplicated in same source", `[
			{"flag":"a","urls":[{"nid":1,"url":"https://a/1"},{"nid":1,"url":"https://a/2"}]}]`},
		{"sid numeric string", `[{"sid":"1","flag":"a","urls":[{"url":"https://a"}]}]`},
		{"nid zero", `[{"flag":"a","urls":[{"nid":0,"url":"https://a"}]}]`},
		{"missing flag", `[{"urls":[{"url":"https://a"}]}]`},
		{"missing urls", `[{"flag":"a"}]`},
		{"missing url", `[{"flag":"a","urls":[{"name":"a"}]}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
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
