package sites

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/siteimport"
	svcsites "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"gorm.io/gorm"
)

// TestD05 is the D05 domain entry for the /admin/domains + /admin/sites HTTP
// slice (docs/AGENTS.md requires a TestDxx entry; run with
// -run '^TestD05$'). It runs the fifteen acceptance endpoints V14324–V14906
// from reference/raw/trace.tsv (lines 188-204) as named subtests, each with a
// success assertion plus the identity/permission/validation counter-example
// the trace row demands — no skip, no empty run.
func TestD05(t *testing.T) {
	t.Run("V14324", testV14324DomainList)
	t.Run("V14368", testV14368DomainCreate)
	t.Run("V14407", testV14407DomainDetail)
	t.Run("V14437", testV14437DomainUpdate)
	t.Run("V14479", testV14479DomainDelete)
	t.Run("V14512", testV14512DomainStatus)
	t.Run("V14555", testV14555SiteList)
	t.Run("V14599", testV14599SiteCreate)
	t.Run("V14642", testV14642SiteDetail)
	t.Run("V14673", testV14673SiteUpdate)
	t.Run("V14715", testV14715SiteDelete)
	t.Run("V14749", testV14749SiteStatus)
	t.Run("V14792", testV14792SiteImportPreview)
	t.Run("V14848", testV14848SiteImport)
	t.Run("V14906", testV14906SiteExport)
}

// newDomainAPI returns a DomainApi over a fresh DB with a wildcard actor.
func newDomainAPI(t *testing.T) (*DomainApi, *gorm.DB) {
	t.Helper()
	svc, db := newDomainSvc(t)
	return NewDomainApi(svc, wildcardActor()), db
}

// idOf extracts the created id (float64) from a success envelope.
func idOf(t *testing.T, env envelope) int64 {
	t.Helper()
	v, ok := env.Data["id"].(float64)
	if !ok {
		t.Fatalf("envelope has no numeric id: %#v", env.Data)
	}
	return int64(v)
}

func testV14324DomainList(t *testing.T) {
	api, _ := newDomainAPI(t)
	r := newDomainRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/domains", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v", w.Code, env)
	}
	if env.Data["items"] == nil || env.Data["pagination"] == nil {
		t.Fatalf("list missing items/pagination: %#v", env.Data)
	}

	// query-boundary counter-example: unknown key and bad page → 422
	for _, q := range []string{"foo=1", "page=0", "per_page=101"} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/domains?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// identity counter-example: resolving actor fails → 401
	if w, _ := doJSON(t, newDomainRouter(NewDomainApi(api.svc, errActor{})), http.MethodGet, "/admin/domains", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	// permission counter-example: nil actor (default deny) → 403
	if w, _ := doJSON(t, newDomainRouter(NewDomainApi(api.svc, nil)), http.MethodGet, "/admin/domains", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
}

func testV14368DomainCreate(t *testing.T) {
	api, db := newDomainAPI(t)
	r := newDomainRouter(api)

	// success: normalize + default bind_id (nil) for site
	w, env := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"EXAMPLE.com.","bind_type":"site"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create = %d / %+v", w.Code, env)
	}
	if env.Data["domain"] != "example.com" || env.Data["bind_id"] != nil {
		t.Fatalf("create domain/bind_id = %#v/%#v", env.Data["domain"], env.Data["bind_id"])
	}

	// duplicate → 422 domain_duplicate
	w, env = doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"example.com","bind_type":"mobile"}`)
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "domain_duplicate" {
		t.Fatalf("duplicate = %d/%q, want 422 domain_duplicate", w.Code, errCode(env))
	}

	// non-site/mobile bind target missing → 422 domain_bind_target_not_found
	// (and the sibling site/mobile branch → site_bind_target_not_found)
	seedType(t, db, 9)
	seedTopic(t, db, 11)
	for _, body := range []struct {
		b    string
		code string
	}{
		{`{"domain":"t.example","bind_type":"type","bind_id":999}`, "domain_bind_target_not_found"},
		{`{"domain":"p.example","bind_type":"topic","bind_id":999}`, "domain_bind_target_not_found"},
		{`{"domain":"s.example","bind_type":"site","bind_id":999}`, "site_bind_target_not_found"},
		{`{"domain":"m.example","bind_type":"mobile","bind_id":999}`, "site_bind_target_not_found"},
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/domains", body.b)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != body.code {
			t.Fatalf("%s = %d/%q, want 422 %s", body.b, w.Code, errCode(env), body.code)
		}
	}
	// positive: existing type bind succeeds
	if w, _ := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"ok.example","bind_type":"type","bind_id":9}`); w.Code != http.StatusOK {
		t.Fatalf("valid type bind = %d, want 200", w.Code)
	}

	// illegal binding domain / enum / sort range / unknown key / wrong type
	for _, body := range []string{
		`{"domain":"exa_mple.com","bind_type":"site"}`,
		`{"domain":"x.example","bind_type":"nope"}`,
		`{"domain":"x.example","bind_type":"site","sort":999999}`,
		`{"domain":"x.example","bind_type":"site","status":2}`,
		`{"domain":"x.example","bind_type":"site","extra":1}`,
		`{"domain":"x.example","bind_type":"site","sort":"5"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/domains", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// permission counter-example: read-only actor must not create → 403
	ro := actorWith(act("/admin/domains", http.MethodGet), act("/admin/domains/:id", http.MethodGet))
	if w, _ := doJSON(t, newDomainRouter(NewDomainApi(api.svc, ro)), http.MethodPost, "/admin/domains", `{"domain":"y.example","bind_type":"site"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without domain.update = %d, want 403", w.Code)
	}
}

func testV14407DomainDetail(t *testing.T) {
	api, _ := newDomainAPI(t)
	r := newDomainRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"detail.example","bind_type":"site"}`)
	id := idOf(t, env)

	w, env := doJSON(t, r, http.MethodGet, "/admin/domains/"+itoa(id), "")
	if w.Code != http.StatusOK || env.Data["domain"] != "detail.example" {
		t.Fatalf("detail = %d / %#v", w.Code, env.Data)
	}

	w, env = doJSON(t, r, http.MethodGet, "/admin/domains/999999", "")
	if w.Code != http.StatusNotFound || errCode(env) != "not_found" {
		t.Fatalf("missing detail = %d/%q, want 404 not_found", w.Code, errCode(env))
	}
}

func testV14437DomainUpdate(t *testing.T) {
	api, _ := newDomainAPI(t)
	r := newDomainRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"upd.example","bind_type":"site"}`)
	id := idOf(t, env)

	// partial update keeps unsubmitted fields
	w, env := doJSON(t, r, http.MethodPut, "/admin/domains/"+itoa(id), `{"sort":5}`)
	if w.Code != http.StatusOK || env.Data["sort"] != float64(5) || env.Data["domain"] != "upd.example" {
		t.Fatalf("update = %d / %#v", w.Code, env.Data)
	}

	// missing target → 404
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/domains/999999", `{"sort":1}`); w.Code != http.StatusNotFound {
		t.Fatalf("update missing = %d, want 404", w.Code)
	}
}

func testV14479DomainDelete(t *testing.T) {
	api, _ := newDomainAPI(t)
	r := newDomainRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"del.example","bind_type":"site"}`)
	id := idOf(t, env)

	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/domains/"+itoa(id), ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d, want 200", w.Code)
	}
	// deleted → 404
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/domains/"+itoa(id), ""); w.Code != http.StatusNotFound {
		t.Fatalf("after delete = %d, want 404", w.Code)
	}
	// delete missing → 404
	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/domains/999999", ""); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing = %d, want 404", w.Code)
	}
}

func testV14512DomainStatus(t *testing.T) {
	api, _ := newDomainAPI(t)
	r := newDomainRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/domains", `{"domain":"st.example","bind_type":"site"}`)
	id := idOf(t, env)

	w, env := doJSON(t, r, http.MethodPut, "/admin/domains/"+itoa(id)+"/status", `{"status":0}`)
	if w.Code != http.StatusOK || env.Data["status"] != float64(0) {
		t.Fatalf("status = %d / %#v", w.Code, env.Data)
	}

	// extra key / out-of-range → 422
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/domains/"+itoa(id)+"/status", `{"status":1,"sort":1}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status extra key = %d, want 422", w.Code)
	}
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/domains/"+itoa(id)+"/status", `{"status":2}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=2 = %d, want 422", w.Code)
	}
}

// newSiteAPI returns a SiteApi over a fresh DB with a wildcard actor.
func newSiteAPI(t *testing.T) *SiteApi {
	t.Helper()
	siteSvc, _, ie, _, _ := newSiteSvc(t)
	return NewSiteApi(siteSvc, ie, wildcardActor())
}

func testV14555SiteList(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/sites", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v", w.Code, env)
	}
	if env.Data["items"] == nil || env.Data["pagination"] == nil {
		t.Fatalf("list missing items/pagination: %#v", env.Data)
	}

	if w, _ := doJSON(t, r, http.MethodGet, "/admin/sites?foo=1", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown query key = %d, want 422", w.Code)
	}
	if w, _ := doJSON(t, newSiteRouter(NewSiteApi(api.svc, api.ie, nil)), http.MethodGet, "/admin/sites", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
}

func testV14599SiteCreate(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"主站","template_dir":"default"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create = %d / %+v", w.Code, env)
	}
	if env.Data["name"] != "主站" || env.Data["status"] != float64(1) || env.Data["sort"] != float64(0) {
		t.Fatalf("create defaults = %#v", env.Data)
	}

	for _, body := range []string{
		`{"name":""}`,
		`{"name":"   "}`,
		`{"name":"x","template_dir":"has space"}`,
		`{"name":"x","status":2}`,
		`{"name":"x","sort":999999}`,
		`{"name":"x","site_url":"pc.example"}`, // convenience key gap → unknown key
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/sites", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}

	// permission counter-example: read-only actor → 403
	ro := actorWith(act("/admin/sites", http.MethodGet), act("/admin/sites/:id", http.MethodGet), act("/admin/sites/export", http.MethodGet))
	if w, _ := doJSON(t, newSiteRouter(NewSiteApi(api.svc, api.ie, ro)), http.MethodPost, "/admin/sites", `{"name":"y"}`); w.Code != http.StatusForbidden {
		t.Fatalf("create without site.update = %d, want 403", w.Code)
	}
}

func testV14642SiteDetail(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"主站"}`)
	id := idOf(t, env)

	w, env := doJSON(t, r, http.MethodGet, "/admin/sites/"+itoa(id), "")
	if w.Code != http.StatusOK || env.Data["name"] != "主站" {
		t.Fatalf("detail = %d / %#v", w.Code, env.Data)
	}
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/sites/999999", ""); w.Code != http.StatusNotFound {
		t.Fatalf("missing detail = %d, want 404", w.Code)
	}
}

func testV14673SiteUpdate(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"s"}`)
	id := idOf(t, env)

	w, env := doJSON(t, r, http.MethodPut, "/admin/sites/"+itoa(id), `{"keywords":"kw"}`)
	if w.Code != http.StatusOK || env.Data["keywords"] != "kw" {
		t.Fatalf("update = %d / %#v", w.Code, env.Data)
	}
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/sites/999999", `{"keywords":"kw"}`); w.Code != http.StatusNotFound {
		t.Fatalf("update missing = %d, want 404", w.Code)
	}
}

func testV14715SiteDelete(t *testing.T) {
	siteSvc, domainSvc, ie, store, _ := newSiteSvc(t)
	api := NewSiteApi(siteSvc, ie, wildcardActor())
	r := newSiteRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"s"}`)
	id := idOf(t, env)

	ctx := context.Background()
	for _, d := range []struct{ domain, bindType string }{
		{"pc.example", "site"},
		{"wap.example", "mobile"},
	} {
		if _, err := domainSvc.Create(ctx, domainInput(d.domain, d.bindType, id)); err != nil {
			t.Fatalf("bind %s: %v", d.domain, err)
		}
	}
	rows, err := store.ListEnabledDomains(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("bound domains before delete = %d/%v, want 2", len(rows), err)
	}

	if w, _ := doJSON(t, r, http.MethodDelete, "/admin/sites/"+itoa(id), ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d, want 200", w.Code)
	}
	// same transaction cleared bound domain rows
	rows, err = store.ListEnabledDomains(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("bound domains survived site delete: %d/%v", len(rows), err)
	}
	if w, _ := doJSON(t, r, http.MethodGet, "/admin/sites/"+itoa(id), ""); w.Code != http.StatusNotFound {
		t.Fatalf("site after delete = %d, want 404", w.Code)
	}
}

func testV14749SiteStatus(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	_, env := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"s"}`)
	id := idOf(t, env)

	w, env := doJSON(t, r, http.MethodPut, "/admin/sites/"+itoa(id)+"/status", `{"status":0}`)
	if w.Code != http.StatusOK || env.Data["status"] != float64(0) {
		t.Fatalf("status = %d / %#v", w.Code, env.Data)
	}
	if w, _ := doJSON(t, r, http.MethodPut, "/admin/sites/"+itoa(id)+"/status", `{"status":1,"sort":2}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status extra key = %d, want 422", w.Code)
	}
}

func testV14792SiteImportPreview(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	content := "pc.example$My Site\n"
	w, env := doMultipart(t, r, "/admin/sites/import/preview", "file", "sites.txt", content, nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("preview = %d / %+v", w.Code, env)
	}
	if env.Data["mode"] != "replace" {
		t.Fatalf("preview mode = %#v, want replace", env.Data["mode"])
	}
	rows, _ := env.Data["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("preview rows = %d, want 1", len(rows))
	}

	// non-txt → 422 upload_ext_forbidden; over-limit → 422 upload_too_large
	if w, env := doMultipart(t, r, "/admin/sites/import/preview", "file", "evil.php", "x", nil); w.Code != http.StatusUnprocessableEntity || errCode(env) != "upload_ext_forbidden" {
		t.Fatalf("non-txt preview = %d/%q, want 422 upload_ext_forbidden", w.Code, errCode(env))
	}
	if w, env := doMultipart(t, r, "/admin/sites/import/preview", "file", "big.txt", strings.Repeat("a", siteimport.MaxFileSize+1), nil); w.Code != http.StatusUnprocessableEntity || errCode(env) != "upload_too_large" {
		t.Fatalf("over-limit preview = %d/%q, want 422 upload_too_large", w.Code, errCode(env))
	}

	// explicit empty mode must 422 (not silently default to replace)
	if w, env := doMultipart(t, r, "/admin/sites/import/preview", "file", "sites.txt", content, map[string]string{"mode": ""}); w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("preview mode=\"\" = %d/%q, want 422 validation_failed", w.Code, errCode(env))
	}

	// preview has its own permission action: holding only the import action
	// must NOT grant preview; holding only the preview action must grant it.
	importOnly := actorWith(act("/admin/sites/import", http.MethodPost))
	if w, _ := doMultipart(t, newSiteRouter(NewSiteApi(api.svc, api.ie, importOnly)), "/admin/sites/import/preview", "file", "sites.txt", content, nil); w.Code != http.StatusForbidden {
		t.Fatalf("preview with only import action = %d, want 403", w.Code)
	}
	previewOnly := actorWith(act("/admin/sites/import/preview", http.MethodPost))
	if w, _ := doMultipart(t, newSiteRouter(NewSiteApi(api.svc, api.ie, previewOnly)), "/admin/sites/import/preview", "file", "sites.txt", content, nil); w.Code != http.StatusOK {
		t.Fatalf("preview with preview action = %d, want 200", w.Code)
	}
}

func testV14848SiteImport(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	content := "pc.example$My Site\n"
	w, env := doMultipart(t, r, "/admin/sites/import", "file", "sites.txt", content, nil)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("import = %d / %+v", w.Code, env)
	}
	if env.Data["created"] != float64(1) {
		t.Fatalf("created = %#v, want 1", env.Data["created"])
	}

	// imported site is visible in the list
	w, env = doJSON(t, r, http.MethodGet, "/admin/sites", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list after import = %d", w.Code)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items after import = %d, want 1", len(items))
	}

	// non-txt → 422 upload_ext_forbidden; missing file → 422 validation_failed
	if w, env := doMultipart(t, r, "/admin/sites/import", "file", "evil.php", "x", nil); w.Code != http.StatusUnprocessableEntity || errCode(env) != "upload_ext_forbidden" {
		t.Fatalf("non-txt import = %d/%q, want 422 upload_ext_forbidden", w.Code, errCode(env))
	}
	if w, env := doMultipart(t, r, "/admin/sites/import", "other", "x.txt", "x", nil); w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
		t.Fatalf("missing file = %d/%q, want 422 validation_failed", w.Code, errCode(env))
	}
}

func testV14906SiteExport(t *testing.T) {
	api := newSiteAPI(t)
	r := newSiteRouter(api)

	if w, _ := doJSON(t, r, http.MethodPost, "/admin/sites", `{"name":"exported"}`); w.Code != http.StatusOK {
		t.Fatalf("seed = %d", w.Code)
	}

	w := doRaw(r, http.MethodGet, "/admin/sites/export")
	if w.Code != http.StatusOK {
		t.Fatalf("export = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != siteimport.ExportContentType {
		t.Fatalf("content-type = %q, want %q", ct, siteimport.ExportContentType)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, siteimport.ExportFilename) {
		t.Fatalf("content-disposition = %q, want filename %q", cd, siteimport.ExportFilename)
	}
	if !strings.Contains(w.Body.String(), "$exported") {
		t.Fatalf("export body = %q, want a line for the exported site", w.Body.String())
	}
}

// domainInput builds a minimal svcsites.DomainInput for binding a domain.
func domainInput(domain, bindType string, bindID int64) svcsites.DomainInput {
	return svcsites.DomainInput{
		Domain:   svcsites.Some(domain),
		BindType: svcsites.Some(bindType),
		BindID:   svcsites.Some(bindID),
	}
}
