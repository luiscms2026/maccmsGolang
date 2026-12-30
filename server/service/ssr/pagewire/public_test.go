package pagewire

import (
	"context"
	"encoding/json"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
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

func TestPlotSearchGateBeforeQuery(test *testing.T) {
	for _, check := range []struct {
		name            string
		enabled         bool
		seconds, status int
	}{
		{"disabled", false, 3, 403},
		{"unavailable cooldown", true, 3, 429},
		{"verification", true, 0, 0},
	} {
		test.Run(check.name, func(test *testing.T) {
			db := newTestDB(test)
			insertConfig(test, db, "search", "enabled", check.enabled)
			insertConfig(test, db, "search", "verify", true)
			insertConfig(test, db, "search", "timespan", check.seconds)
			wiring, err := New(db, nil, "", nil)
			if err != nil {
				test.Fatal(err)
			}
			response, err := wiring.Resolve.Resolve(test.Context(), resolve.Request{Method: "GET", Path: "/plot/search", Query: map[string][]string{"wd": {"Film"}}})
			if err != nil || response.Status != check.status || response.License != nil || len(response.Body) != 0 {
				test.Fatalf("status=%d, err=%v", response.Status, err)
			}
			if check.status == 0 {
				if response.Page == nil || !response.Page.NoStore || response.Page.Data.Verify == nil || response.Page.Data.Verify.VerifyType != "search" || response.Page.Data.Verify.VerifyCookie != "mac_verify_search" {
					test.Fatal("missing private search verification wall")
				}
			} else if response.Kind != resolve.KindReject || response.Page != nil {
				test.Fatal("rejection exposed plot data")
			}
		})
	}
}

func TestTypeShowBeforeContent(t *testing.T) {
	db := newTestDB(t)
	insertConfig(t, db, "content_list", "verify", true)
	wiring, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Method: "GET", Path: "/type/example", Query: map[string][]string{"lang": {"普通话"}}})
	if err != nil || response.Page == nil || response.Page.Data.Verify == nil || response.Page.Data.Verify.VerifyType != "show" || !response.Page.NoStore || response.License != nil {
		t.Fatalf("expected private verification wall, status=%d err=%v", response.Status, err)
	}
}

func TestGateAndOrderOwnership(t *testing.T) {
	db := newTestDB(t)
	insertConfig(t, db, "site", "publish_status", true)
	insertConfig(t, db, "lang", "enabled", []string{"zh-Hans"})
	wiring, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(path string, entered bool) resolve.Response {
		response, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Path: path, Method: "GET", PublishEntered: entered})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	if gate := fetch("/", false); gate.Page == nil || gate.Page.Template != "publish.html" || !gate.Page.NoStore || gate.License != nil {
		t.Fatal("gate did not precede home")
	}
	if enter := fetch("/site-publish/enter", false); !enter.PublishEnter || enter.Location != "/" || enter.Status != 302 {
		t.Fatal("missing gate cookie")
	}
	if home := fetch("/", true); home.Page == nil || home.Page.Template != "default/index" || !home.Page.NoStore {
		t.Fatal("entered home not private")
	}
	if guest := fetch("/user/index", false); guest.Page == nil || guest.Page.Canonical != "" || !guest.Page.NoStore {
		t.Fatal("guest center")
	}
	if private := fetch("/user/orders", false); private.Location != "/user/login" {
		t.Fatal("guest orders")
	}
	if err := db.Exec(`CREATE TABLE payment_order(id INTEGER PRIMARY KEY,user_id INTEGER,code TEXT,status INTEGER,price TEXT,points INTEGER,pay_type TEXT,paid_at DATETIME,remarks TEXT,created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO payment_order(id,user_id,code,created_at) VALUES (1,17,'OWN','2026-01-01'),(2,18,'OTHER','2026-01-02')`).Error; err != nil {
		t.Fatal(err)
	}
	wiring.Resolve.WithVisibility(func(context.Context, resolve.Request) (*visibility.Scope, error) {
		return &visibility.Scope{MemberEnabled: true, UserID: 17}, nil
	})
	for _, code := range []string{"OWN", "OTHER"} {
		response, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Method: "GET", Path: "/user/order-info", Query: map[string][]string{"code": {code}}})
		if err != nil {
			t.Fatal(err)
		}
		if code == "OWN" {
			if response.Page == nil || !response.Page.NoStore || response.License != nil || len(response.Page.Data.Items) == 0 {
				t.Fatal("own order")
			}
		} else if response.Status != 404 || response.Page != nil {
			t.Fatal("foreign order")
		}
	}
}

func TestPreviousRoute(t *testing.T) {
	db := newTestDB(t)
	seedVod(t, db, "影片", "", 1)
	seedSite(t, db, "primary.example", 1)
	for _, sql := range []string{`CREATE TABLE url_rule_history(id INTEGER,type TEXT,old_template TEXT,replaced_at DATETIME)`, `INSERT INTO url_rule_history VALUES(1,'vod','/old/{id}.html',NULL)`} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	wiring, err := New(db, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for path, status := range map[string]int{"/old/1.html": 301, "/old/2.html": 404, "/unregistered": 404} {
		result, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Host: "primary.example", Path: path, Method: "GET"})
		if err != nil || result.Status != status || result.License != nil || status == 301 && result.Location != "https://primary.example/vod/1.html" {
			t.Errorf("%s: %d %s %v", path, result.Status, result.Location, err)
		}
	}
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
