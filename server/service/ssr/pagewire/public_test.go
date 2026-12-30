package pagewire

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

type replayStore struct{ store *cachewrite.MemoryStore }

func (reader replayStore) Get(_ context.Context, key string) (string, bool, error) {
	payload, _, found := reader.store.Get(key)
	value, err := json.Marshal(map[string]string{"body": string(payload.Body), "response_type": payload.ResponseType})
	return string(value), found, err
}

func TestPublicVariants(t *testing.T) {
	db := newTestDB(t)
	siteID := seedSite(t, db, "main.example", 1)
	if err := db.Model(&sites.Site{}).Where("id=?", siteID).Updates(map[string]any{"template_dir": "kanju", "mob_template_dir": "lulu", "html_dir": "sitepage", "ads_dir": "siteads"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&sites.Domain{Domain: "m.example", BindType: "mobile", BindID: &siteID, Status: 1}).Error; err != nil {
		t.Fatal(err)
	}
	seedVod(t, db, "首屏内容", "", 1)
	wiring, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := cachepolicy.New(cachepolicy.Config{Enabled: true})
	version := newContentVersion(newFakeVersionStore(), "")
	store := cachewrite.NewMemoryStore()
	writer := cachewrite.New(cachewrite.Config{Policy: policy, Store: store, State: &stateChecker{version: version, sites: fakeSiteResolver{site: &resolve.Site{Published: true}}}})
	service := wiring.Resolve.WithLicenses(resolve.NewLicenseIssuer(policy, version, resolve.LicenseConfig{})).WithGate(cachegate.New(cachegate.Config{Policy: policy, Reader: replayStore{store}}))
	fetch := func(host string) resolve.Response {
		result, err := service.Resolve(t.Context(), resolve.Request{Method: "GET", Path: "/", Host: host})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := fetch("main.example")
	if first.License == nil || first.Page.Template != "kanju/index" || first.License.HTMLDir != "sitepage" || first.License.AdsVariant != "siteads" {
		t.Fatal("missing site variant")
	}
	outcome := writer.Write(t.Context(), cachewrite.Request{License: *first.License, Body: []byte("合成回放"), ContentType: "text/html", Status: 200, Cacheable: true})
	if !outcome.Written {
		t.Fatalf("write: %+v", outcome)
	}
	if hit := fetch("main.example"); hit.Kind != resolve.KindHit || string(hit.Body) != "合成回放" {
		t.Fatal("missing replay")
	}
	if mobile := fetch("m.example"); mobile.Page == nil || mobile.Page.Template != "lulu/index" {
		t.Fatal("wrong mobile variant")
	}
	if err := db.Exec("UPDATE vod SET status=0").Error; err != nil {
		t.Fatal(err)
	}
	if changed := fetch("main.example"); changed.Page == nil || len(changed.Page.Data.Items) != 0 {
		t.Fatal("stale replay")
	}
}
