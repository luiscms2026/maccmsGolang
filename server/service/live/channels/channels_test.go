package channels

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
)

func normalize(t *testing.T, raw string) ([]URL, error) {
	t.Helper()
	return NormalizeURLs(json.RawMessage(raw))
}

// wantValidation asserts NormalizeURLs rejects raw with validation_failed.
func wantValidation(t *testing.T, raw string) {
	t.Helper()
	_, err := normalize(t, raw)
	if err == nil {
		t.Fatalf("NormalizeURLs(%s) = nil, want validation_failed", raw)
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("NormalizeURLs(%s) code = %q, want %q", raw, got, CodeValidationFailed)
	}
}

// sorts returns the allocated Sorts of urls in order.
func sorts(urls []URL) []int {
	out := make([]int, len(urls))
	for i, u := range urls {
		out[i] = u.Sort
	}
	return out
}

func TestNormalizeURLsPreservesExplicitGap(t *testing.T) {
	// D13 exit assertion: explicit sort gap (1,3,7) must not be compressed or
	// renumbered — each line keeps its sort and its quality/protocol/url.
	urls, err := normalize(t, `[
		{"sort":1,"quality":"标清","protocol":"hls","url":"https://example.com/1.m3u8"},
		{"sort":3,"quality":"高清","protocol":"flv","url":"https://example.com/3.flv"},
		{"sort":7,"quality":"超清","protocol":"rtmp","url":"rtmp://example.com/7"}
	]`)
	if err != nil {
		t.Fatalf("NormalizeURLs = %v, want nil", err)
	}
	if want := []int{1, 3, 7}; !reflect.DeepEqual(sorts(urls), want) {
		t.Fatalf("sorts = %v, want %v", sorts(urls), want)
	}
	want := []URL{
		{Sort: 1, Quality: "标清", Protocol: "hls", URL: "https://example.com/1.m3u8"},
		{Sort: 3, Quality: "高清", Protocol: "flv", URL: "https://example.com/3.flv"},
		{Sort: 7, Quality: "超清", Protocol: "rtmp", URL: "rtmp://example.com/7"},
	}
	if !reflect.DeepEqual(urls, want) {
		t.Fatalf("urls = %#v, want %#v", urls, want)
	}
}

func TestNormalizeURLsAllDefaultSortBecomesSequence(t *testing.T) {
	urls, err := normalize(t, `[
		{"quality":"q","protocol":"hls","url":"https://example.com/1"},
		{"quality":"q","protocol":"hls","url":"https://example.com/2"},
		{"quality":"q","protocol":"hls","url":"https://example.com/3"}
	]`)
	if err != nil {
		t.Fatalf("NormalizeURLs = %v, want nil", err)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(sorts(urls), want) {
		t.Fatalf("sorts = %v, want %v", sorts(urls), want)
	}
}

func TestNormalizeURLsMixedGapStartsAfterMaxExplicit(t *testing.T) {
	// v11 SequenceNumberAllocator: the fill start is decided once from the
	// whole batch's explicit values, so [1, _, 3, _] yields [1, 4, 3, 5],
	// not a per-entry scan-forward [1, 2, 3, 4].
	urls, err := normalize(t, `[
		{"sort":1,"quality":"q","protocol":"hls","url":"https://e/1"},
		{"quality":"q","protocol":"hls","url":"https://e/2"},
		{"sort":3,"quality":"q","protocol":"hls","url":"https://e/3"},
		{"quality":"q","protocol":"hls","url":"https://e/4"}
	]`)
	if err != nil {
		t.Fatalf("NormalizeURLs = %v, want nil", err)
	}
	if want := []int{1, 4, 3, 5}; !reflect.DeepEqual(sorts(urls), want) {
		t.Fatalf("sorts = %v, want %v", sorts(urls), want)
	}
}

func TestNormalizeURLsEmptyArrayAndEmptyObject(t *testing.T) {
	for _, raw := range []string{`[]`, `{}`} {
		urls, err := normalize(t, raw)
		if err != nil {
			t.Fatalf("NormalizeURLs(%s) = %v, want nil", raw, err)
		}
		if len(urls) != 0 {
			t.Fatalf("NormalizeURLs(%s) = %d urls, want 0", raw, len(urls))
		}
	}
}

func TestNormalizeURLsSchemeWhitelist(t *testing.T) {
	// The live whitelist is http/https/rtmp only (not the play or generic
	// lists). A value with no scheme header is always allowed; the raw value
	// is stored unchanged.
	accepted := []struct {
		name string
		url  string
	}{
		{"http", "http://example.com/1.m3u8"},
		{"https", "https://example.com/1.m3u8"},
		{"rtmp", "rtmp://example.com/1"},
		{"no scheme", "//example.com/1.m3u8"},
		{"relative", "1.m3u8"},
	}
	for _, c := range accepted {
		t.Run(c.name, func(t *testing.T) {
			urls, err := normalize(t, `[{"quality":"q","protocol":"hls","url":"`+c.url+`"}]`)
			if err != nil {
				t.Fatalf("NormalizeURLs url=%q = %v, want nil", c.url, err)
			}
			if urls[0].URL != c.url {
				t.Fatalf("url stored = %q, want %q (raw value must be kept)", urls[0].URL, c.url)
			}
		})
	}

	rejected := []struct {
		name string
		url  string
	}{
		{"javascript", "javascript:alert(1)"},
		{"javascript html entity", "javascript&#58;alert(1)"},
		{"javascript percent", "javascript%3Aalert(1)"},
		{"javascript full-width colon", "javascript：alert(1)"},
		{"data", "data:text/html,x"},
		{"ftp is not in live whitelist", "ftp://example.com/1"},
		{"rtmps is play-only", "rtmps://example.com/live"},
		{"rtsp is play-only", "rtsp://example.com/live"},
		{"magnet is down-only", "magnet:?xt=urn:btih:abc"},
		{"ed2k is down-only", "ed2k://|file|x|1|abc|/"},
		{"thunder is down-only", "thunder://QUFodHRw"},
	}
	for _, c := range rejected {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, `[{"quality":"q","protocol":"hls","url":"`+c.url+`"}]`)
		})
	}
}

func TestNormalizeURLsRejectsProtocol(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"unknown protocol dash", `[{"quality":"q","protocol":"dash","url":"https://e/1"}]`},
		{"http protocol not live", `[{"quality":"q","protocol":"http","url":"https://e/1"}]`},
		{"protocol case sensitive", `[{"quality":"q","protocol":"HLS","url":"https://e/1"}]`},
		{"missing protocol", `[{"quality":"q","url":"https://e/1"}]`},
		{"null protocol", `[{"quality":"q","protocol":null,"url":"https://e/1"}]`},
		{"numeric protocol", `[{"quality":"q","protocol":1,"url":"https://e/1"}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizeURLsRejectsSort(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"duplicate sort", `[
			{"sort":1,"quality":"q","protocol":"hls","url":"https://e/1"},
			{"sort":1,"quality":"q","protocol":"hls","url":"https://e/2"}]`},
		{"sort zero", `[{"sort":0,"quality":"q","protocol":"hls","url":"https://e/1"}]`},
		{"sort 256", `[{"sort":256,"quality":"q","protocol":"hls","url":"https://e/1"}]`},
		{"sort numeric string", `[{"sort":"3","quality":"q","protocol":"hls","url":"https://e/1"}]`},
		{"sort float", `[{"sort":1.0,"quality":"q","protocol":"hls","url":"https://e/1"}]`},
		{"sort negative", `[{"sort":-1,"quality":"q","protocol":"hls","url":"https://e/1"}]`},
		{"sort null", `[{"sort":null,"quality":"q","protocol":"hls","url":"https://e/1"}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizeURLsSort255PlusOneDefaultOverflows(t *testing.T) {
	// Explicit 255 leaves no room to allocate a missing sort: overflow is a
	// validation_failed (v11 AdminLiveHttpTest 保号 case).
	wantValidation(t, `[
		{"sort":255,"quality":"q","protocol":"hls","url":"https://e/1"},
		{"quality":"q","protocol":"hls","url":"https://e/2"}]`)
}

func TestNormalizeURLsRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"unknown key", `[{"quality":"q","protocol":"hls","url":"https://e/1","extra":1}]`},
		{"missing quality", `[{"protocol":"hls","url":"https://e/1"}]`},
		{"missing url", `[{"quality":"q","protocol":"hls"}]`},
		{"empty quality", `[{"quality":"  ","protocol":"hls","url":"https://e/1"}]`},
		{"empty url", `[{"quality":"q","protocol":"hls","url":""}]`},
		{"null quality", `[{"quality":null,"protocol":"hls","url":"https://e/1"}]`},
		{"numeric quality", `[{"quality":1,"protocol":"hls","url":"https://e/1"}]`},
		{"entry is array", `[["sort",1]]`},
		{"entry is empty object", `[{}]`},
		{"entry is scalar", `["x"]`},
		{"raw is non-empty object", `{"sort":1}`},
		{"raw is scalar", `"x"`},
		{"raw is null", `null`},
		{"51 entries", urlsWithCount(51)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantValidation(t, c.raw)
		})
	}
}

func TestNormalizeURLsMaxBoundaries(t *testing.T) {
	// sort=255 is valid; a 30-rune quality is valid; a 31-rune quality is not.
	if _, err := normalize(t, `[{"sort":255,"quality":"q","protocol":"hls","url":"https://e/1"}]`); err != nil {
		t.Fatalf("sort=255 = %v, want nil", err)
	}

	longQuality := ""
	for i := 0; i < 30; i++ {
		longQuality += "a"
	}
	if _, err := normalize(t, `[{"quality":"`+longQuality+`","protocol":"hls","url":"https://e/1"}]`); err != nil {
		t.Fatalf("30-rune quality = %v, want nil", err)
	}
	tooLongQuality := longQuality + "a"
	wantValidation(t, `[{"quality":"`+tooLongQuality+`","protocol":"hls","url":"https://e/1"}]`)
}

func TestNormalizeURLsTrimsAndGuardsStrings(t *testing.T) {
	// quality/url are trimmed with PHP trim; format/control chars are rejected
	// after trimming (a form feed is preserved by PHP trim and then rejected).
	urls, err := normalize(t, `[{"quality":"  高清  ","protocol":"hls","url":"  https://e/1.m3u8  "}]`)
	if err != nil {
		t.Fatalf("NormalizeURLs = %v, want nil", err)
	}
	if urls[0].Quality != "高清" {
		t.Fatalf("quality = %q, want %q", urls[0].Quality, "高清")
	}
	if urls[0].URL != "https://e/1.m3u8" {
		t.Fatalf("url = %q, want trimmed", urls[0].URL)
	}

	wantValidation(t, `[{"quality":"q\f","protocol":"hls","url":"https://e/1"}]`)
}

func TestValidationCode(t *testing.T) {
	if got := ValidationCode(&ValidationError{Code: CodeValidationFailed}); got != CodeValidationFailed {
		t.Fatalf("ValidationCode = %q, want %q", got, CodeValidationFailed)
	}
	if got := ValidationCode(nil); got != "" {
		t.Fatalf("ValidationCode(nil) = %q, want empty", got)
	}
}

// urlsWithCount builds a JSON array of n valid urls entries without sort, used
// to exercise the 50-entry cap.
func urlsWithCount(n int) string {
	out := "["
	for i := 0; i < n; i++ {
		if i > 0 {
			out += ","
		}
		out += `{"quality":"q","protocol":"hls","url":"https://e/` + strconv.Itoa(i) + `"}`
	}
	return out + "]"
}
