package ssr_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/ssr"
)

func TestLanguageHTTP(t *testing.T) {
	for _, theme := range []string{"default", "kanju", "lulu"} {
		t.Run(theme, func(t *testing.T) {
			t.Parallel()
			api := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/internal/v1/pages/resolve" {
					t.Errorf("unexpected API %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				m := page.Model{Language: &i18n.Routing{Default: "zh-Hans", Lang: "en", Enabled: []string{"zh-Hans", "en"}, Theme: theme, Routed: true}, Template: theme + "/actor/index", Data: page.Data{Actors: &page.ActorData{SiteName: "Cinema", Items: []page.ActorCard{{ID: 1, Name: "演员 <b>"}}, Pagination: page.ActorPagination{Page: 1, TotalPages: 2}}}}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(pageapi.ResolveResponse{Kind: "miss", Page: &m})
			}))
			h := ssr.NewHandler(pageapi.New(api.URL, time.Second), discardLogger(), time.Second)
			get := func(path string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				if w.Code != 200 {
					t.Fatalf("%s: %d", path, w.Code)
				}
				return w
			}
			s := get("/en/actor").Body.String()
			for _, text := range []string{`<html lang="en"`, `<title>Actors - Cinema</title>`, `演员 &lt;b&gt;`, `Next`} {
				if !strings.Contains(s, text) {
					t.Errorf("missing %q: %.700s", text, s)
				}
			}
			if strings.Contains(s, "下一页") || strings.Contains(s, "暂无内容") {
				t.Fatal("untranslated UI")
			}
			if theme == "default" {
				if !strings.Contains(s, `data-lang-routed="1"`) || strings.Contains(s, "app-i18n-") {
					t.Fatal("default routing")
				}
				return
			}
			path := "/theme/" + theme + "/asset/js/app-i18n-en.js"
			for _, text := range []string{`data-k-url-lang="en"`, "window.__" + theme + "I18nRouting", `enabled: ["zh-Hans","en"]`, path + "?v=", ` defer></script>`} {
				if !strings.Contains(s, text) {
					t.Errorf("missing %q: %.700s", text, s)
				}
			}
			asset := get(path)
			if asset.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(asset.Body.String(), `window.__kanjuMsg={"en":`) {
				t.Fatal("invalid client dictionary")
			}
		})
	}
}
