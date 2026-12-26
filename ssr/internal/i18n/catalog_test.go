package i18n

import (
	"html/template"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPacks(t *testing.T) {
	for _, theme := range []string{"kanju", "lulu"} {
		for _, lang := range []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"} {
			if s := T(theme, "pt_actor", lang); s == "pt_actor" || s == "" {
				t.Fatal(theme, lang)
			}
			w := httptest.NewRecorder()
			if !ServeAsset(w, httptest.NewRequest("GET", "/theme/"+theme+"/asset/js/app-i18n-"+lang+".js", nil)) || !strings.Contains(w.Body.String(), `window.__kanjuMsg={"`+lang+`":`) {
				t.Fatal(theme, lang)
			}
		}
	}
	if T("lulu", "pt_actor", "xx") != "演员" || T("kanju", "not_a_key", "ja") != "not_a_key" || T("default", "title_verify", "en") != "Security check" {
		t.Fatal("fallback chain")
	}
	if Chapter("lulu", "en", "", 17) != "Chapter 17" || Chapter("kanju", "en", "第3章", 17) != "第3章" {
		t.Fatal("title precedence")
	}
	r := Routing{Lang: `en"><script>`, Enabled: []string{"zh-Hans", "xx", "zh-Hans"}}.Normalize()
	if r.Lang != Default || len(r.Enabled) != 1 {
		t.Fatal(r)
	}
	if ServeAsset(httptest.NewRecorder(), httptest.NewRequest("GET", "/theme/kanju/asset/js/app-i18n-xx.js", nil)) {
		t.Fatal("unexpected locale asset")
	}
	nav := template.HTML(`<nav aria-label="频道" data-lang-aria-label="string_type_channel"><span data-lang="string_home">首页</span><span>首页</span></nav>`)
	if got := string(ChannelNav(nav, "en")); !strings.Contains(got, ">Home</span><span>首页</span>") || strings.Contains(got, "频道") {
		t.Fatal(got)
	}
}
