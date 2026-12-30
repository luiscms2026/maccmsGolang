package pagewire

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreview"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/actor"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type previewDirs struct{}

func (previewDirs) Exists(context.Context, string) (bool, error) { return true, nil }

func TestPageCacheActions(t *testing.T) {
	db, kv := openMySQL(t), openValkey(t)
	resetSchema(t, db)
	insertConfigRow(t, db, "page_cache", "enabled", true)
	insertConfigRow(t, db, "template", "design_preview_secret", strings.Repeat("test", 12))
	for _, sql := range []string{"DROP TABLE IF EXISTS actor", actor.Migrations()[0].Up[0], "INSERT INTO actor(name,status) VALUES ('Alex',1),('Lee',1)"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.Exec("DROP TABLE IF EXISTS actor") })
	unbound, err := New(db, kv, "cache01:", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := unbound.Resolve.Resolve(t.Context(), resolve.Request{Method: "GET", Host: "unknown.example", Path: "/"}); err != nil || res.Page == nil || res.License != nil {
		t.Fatalf("missing domain: %+v %v", res, err)
	}
	insertConfigRow(t, db, "site", "url", "https://cache.example")
	ctx := context.Background()
	link, err := themepreview.New(previewSecret{db}, themepreview.WithDirLister(previewDirs{})).PreviewLink(ctx, "default", "/")
	if err != nil {
		t.Fatal(err)
	}
	w, err := New(db, kv, "cache01:", nil)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("ca", 32)
	api, err := internalpage.New(token, w.Resolve, w.Cache)
	if err != nil {
		t.Fatal(err)
	}
	get := func(in resolve.Request) resolve.Response {
		t.Helper()
		in.Method, in.Host = "GET", "cache.example"
		if in.Path == "" {
			in.Path = "/"
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", resolve.InternalResolvePath, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		api.ServeHTTP(out, r)
		var res resolve.Response
		if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &res) != nil {
			t.Fatalf("resolve: %d %s", out.Code, out.Body)
		}
		return res
	}
	first := get(resolve.Request{})
	if first.License == nil || !slices.Equal(first.License.AllowedKeys, []string{"tab"}) {
		t.Fatalf("home licence: %+v", first.License)
	}
	write := func(lic cachewrite.License, body string) cachewrite.Outcome {
		return w.Cache.Write(ctx, cachewrite.Request{License: lic, Body: []byte(body), Status: 200, Cacheable: true, ContentType: "text/html"})
	}
	changed := *first.License
	changed.Route = "/actor"
	if result := write(changed, "changed"); result.Written {
		t.Fatal("accepted a different route from the one issued")
	}
	if result := write(*first.License, "published"); !result.Written {
		t.Fatal(result.Reason)
	}
	preview := map[string][]string{"td_preview": {"1"}, "td_theme": {"default"}, "td_pt": {link.Token}}
	for _, request := range []resolve.Request{{HtmxRequest: true}, {AjaxTemplate: true}, {Query: preview}} {
		res := get(request)
		if res.Kind != resolve.KindMiss || res.Page == nil || !res.Page.NoStore || res.License != nil || len(res.Body) != 0 {
			t.Fatalf("expected only fresh page, got %+v", res)
		}
	}
	preview["td_pt"] = []string{"invalid"}
	preview["by"] = []string{"rnd"}
	if res := get(resolve.Request{Query: preview}); res.Kind != resolve.KindHit || string(res.Body) != "published" {
		t.Fatalf("unrelated filters or invalid preview changed home: %+v", res)
	}
	if res := get(resolve.Request{Query: map[string][]string{"tab": {"hot"}}}); res.License == nil || res.License.Query["tab"] != "hot" {
		t.Fatalf("home tab not isolated: %+v", res)
	}
	list := func(q map[string][]string) resolve.Response { return get(resolve.Request{Path: "/actor", Query: q}) }
	for _, q := range []map[string][]string{{"order": {"rnd"}}, {"by": {"id", " RND "}, "order": {"asc"}}} {
		res := list(q)
		if res.Page == nil || res.Page.Data.Actors == nil || res.Page.Data.Actors.ListQuery["order"] != "rnd" || res.License != nil {
			t.Fatalf("random list: %+v", res)
		}
	}
	ordered := list(map[string][]string{"by": {"rnd", " ID "}, "order": {"asc"}, "verify_token": {"private"}})
	if ordered.License == nil || !slices.Equal(ordered.License.AllowedKeys, actorpage.PageQueryKeys()) || len(ordered.License.Query) != 2 || ordered.Page.Data.Actors.Items[0].Name != "Alex" || !write(*ordered.License, "ordered").Written {
		t.Fatalf("legacy list: %+v", ordered)
	}
	if hit := list(map[string][]string{"order": {"id"}, "sort": {"asc"}}); hit.Kind != resolve.KindHit || string(hit.Body) != "ordered" {
		t.Fatalf("normalized replay: %+v", hit)
	}
	for _, key := range []string{"order", "by"} {
		lic := *first.License
		lic.AllowedKeys, lic.Query = actorpage.PageQueryKeys(), map[string]any{key: "rnd"}
		if result := write(lic, "random"); result.Written || result.Reason != cachewrite.ReasonBypass {
			t.Fatalf("%s random backfill: %+v", key, result)
		}
	}
}
