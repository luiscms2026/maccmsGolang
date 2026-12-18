package sitemaps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemapbuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/gin-gonic/gin"
)

// TestD05 is the D05 domain entry for the /admin/sitemaps HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// runs the two acceptance endpoints V42850 (GET list) and V42886 (POST build)
// from reference/raw/trace.tsv (lines 716-717) as named subtests, each with a
// success assertion plus the identity/permission/validation counter-examples
// the trace rows demand — no skip, no empty run. The list endpoint uses the
// real sitemapbuild.Service.AdminList over synthetic providers (proving the
// reuse), and the build endpoint uses a recording trigger (proving the enqueue
// contract: key sitemap_build, admin id recorded, no synchronous generation).
func TestD05(t *testing.T) {
	t.Run("V42850", testV42850List)
	t.Run("V42886", testV42886Build)
}

func testV42850List(t *testing.T) {
	svc, _ := newRealService(t, manifestFor("main.example"))
	api := NewSitemapsApi(svc, &fakeTrigger{run: schedule.Run{}}, wildcardActor())
	r := newRouter(api)

	// success: 200, code=0, items wrapped under "items", exactly the adminList
	// rows (site domain only; mobile excluded by resolveTargets).
	w, env := doJSON(t, r, http.MethodGet, "/admin/sitemaps", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v, want 200 code=0", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1 (main.example; mobile excluded)", len(items))
	}
	first, _ := items[0].(map[string]any)
	if first["domain"] != "main.example" || first["bind_type"] != "site" {
		t.Fatalf("item = %#v, want domain=main.example bind_type=site", first)
	}
	if first["generated"] != true || first["url_count"] != float64(5) || first["shard_count"] != float64(1) {
		t.Fatalf("item = %#v, want generated=true url_count=5 shard_count=1", first)
	}
	shards, _ := first["shards"].([]any)
	if len(shards) != 1 || shards[0] != "sitemaps/main.example/sitemap-1.xml" {
		t.Fatalf("shards = %#v, want [sitemaps/main.example/sitemap-1.xml]", first["shards"])
	}

	// query-boundary counter-example: ANY query string → 422 (v11
	// $this->request->get() !== []), no exception for page/per_page.
	for _, q := range []string{"page=1", "per_page=20", "foo=1", "foo", "=", "a=&b="} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/sitemaps?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("query %q = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// service failure counter-example: a provider error surfaces 500, never a
	// silent empty list.
	errSvc := sitemapbuild.New(
		urlrule.New(urlrule.DefaultConfig(), nil),
		&fakeDomains{rows: nil, main: "", site: "", err: errors.New("db down")},
		fakeContent{},
		&memStore{objects: map[string][]byte{}},
		sitemapbuild.Config{},
	)
	if w, env := doJSON(t, newRouter(NewSitemapsApi(errSvc, &fakeTrigger{run: schedule.Run{}}, wildcardActor())), http.MethodGet, "/admin/sitemaps", ""); w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("list with failing provider = %d/%q, want 500 internal_error", w.Code, errCode(env))
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, &fakeTrigger{run: schedule.Run{}}, errActor{})), http.MethodGet, "/admin/sitemaps", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, &fakeTrigger{run: schedule.Run{}}, nil)), http.MethodGet, "/admin/sitemaps", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
	// update-only actor must not read → 403.
	upd := actorWith(act("/admin/sitemaps/build", http.MethodPost))
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, &fakeTrigger{run: schedule.Run{}}, upd)), http.MethodGet, "/admin/sitemaps", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list without sitemap.read = %d, want 403", w.Code)
	}
}

func testV42886Build(t *testing.T) {
	svc, store := newRealService(t, nil)
	trigger := &fakeTrigger{run: schedule.Run{
		ID:          7,
		ScheduleKey: "sitemap_build",
		TriggerType: "manual",
		Status:      schedule.RunStatusRunning,
		AdminID:     int64Ptr(1),
		StartedAt:   time.Date(2026, 12, 18, 2, 3, 4, 0, time.UTC),
	}}
	api := NewSitemapsApi(svc, trigger, wildcardActor())
	r := newRouter(api)

	// success: 201, code=0, the running run view; trigger called once with
	// key=sitemap_build and the resolved admin id.
	w, env := doJSON(t, r, http.MethodPost, "/admin/sitemaps/build", "")
	if w.Code != http.StatusCreated || env.Code != 0 {
		t.Fatalf("build = %d / %+v, want 201 code=0", w.Code, env)
	}
	if env.Data["id"] != float64(7) || env.Data["schedule_key"] != "sitemap_build" || env.Data["status"] != "running" {
		t.Fatalf("build data = %#v, want id=7 schedule_key=sitemap_build status=running", env.Data)
	}
	if env.Data["admin_id"] != float64(1) || env.Data["started_at"] != "2026-12-18 02:03:04" {
		t.Fatalf("build data = %#v, want admin_id=1 started_at formatted", env.Data)
	}
	if len(trigger.calls) != 1 || trigger.calls[0].key != "sitemap_build" || trigger.calls[0].adminID != 1 {
		t.Fatalf("trigger calls = %+v, want one call on sitemap_build with admin_id=1", trigger.calls)
	}

	// 不同步生成 (no synchronous generation): the adapter never calls
	// sitemapbuild.Build — the object store stays empty (no manifest/shards).
	if len(store.objects) != 0 {
		t.Fatalf("build synchronously generated artifacts: %v", store.objects)
	}

	// body counter-example: any non-empty body → 422, no trigger call, no
	// side effect.
	for _, body := range []string{
		`{"domain":"main.example"}`, `{"extra":1}`, `[1,2]`, `"x"`, `123`, `true`, `{`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/sitemaps/build", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("body %q = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	// empty object `{}` and JSON null are "no data" → accepted (v11
	// (array)json_decode('{}', true) === []).
	for _, body := range []string{`{}`, `null`} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/sitemaps/build", body)
		if w.Code != http.StatusCreated || env.Code != 0 {
			t.Fatalf("body %q = %d/%q, want 201 (no data)", body, w.Code, errCode(env))
		}
	}
	if len(trigger.calls) != 3 {
		t.Fatalf("trigger calls = %d, want 3 (1 success + {} + null); invalid bodies must not enqueue", len(trigger.calls))
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, trigger, errActor{})), http.MethodPost, "/admin/sitemaps/build", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("build with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, trigger, nil)), http.MethodPost, "/admin/sitemaps/build", ""); w.Code != http.StatusForbidden {
		t.Fatalf("build with nil actor = %d, want 403", w.Code)
	}
	// read-only actor must not build → 403.
	ro := actorWith(act("/admin/sitemaps", http.MethodGet))
	if w, _ := doJSON(t, newRouter(NewSitemapsApi(svc, trigger, ro)), http.MethodPost, "/admin/sitemaps/build", ""); w.Code != http.StatusForbidden {
		t.Fatalf("build without sitemap.update = %d, want 403", w.Code)
	}

	// trigger failure mapping: an already-running schedule key surfaces 422
	// (schedule_already_running), never a false 201.
	busy := &fakeTrigger{err: schedule.ErrScheduleAlreadyRunning}
	w, env = doJSON(t, newRouter(NewSitemapsApi(svc, busy, wildcardActor())), http.MethodPost, "/admin/sitemaps/build", "")
	if w.Code != http.StatusUnprocessableEntity || errCode(env) != "schedule_already_running" {
		t.Fatalf("already-running build = %d/%q, want 422 schedule_already_running", w.Code, errCode(env))
	}

	// fault-injection: an unwired enqueuer (ErrEnqueueUnavailable) must 500,
	// never a false 201 "accepted" (缺依赖绝不返回假成功).
	unwired := &fakeTrigger{err: schedule.ErrEnqueueUnavailable}
	w, env = doJSON(t, newRouter(NewSitemapsApi(svc, unwired, wildcardActor())), http.MethodPost, "/admin/sitemaps/build", "")
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("unwired-enqueuer build = %d/%q, want 500 internal_error", w.Code, errCode(env))
	}
}

// --- synthetic service helpers (no database / network / credentials) ---

// fakeDomains implements sitemapbuild.DomainProvider over synthetic rows.
type fakeDomains struct {
	rows []seo.DomainRow
	main string
	site string
	err  error
}

func (f *fakeDomains) Rows(context.Context) ([]seo.DomainRow, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

func (f *fakeDomains) MainDomain(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.main, nil
}

func (f *fakeDomains) SiteURL(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.site, nil
}

// fakeContent implements sitemapbuild.ContentStore over nothing: AdminList
// never walks content (no type/topic binds in these fixtures).
type fakeContent struct{}

func (fakeContent) WalkTypes(context.Context, func(sitemapbuild.TypeRow) error) error {
	return nil
}
func (fakeContent) WalkVods(context.Context, *int64, func(sitemapbuild.VodRow) error) error {
	return nil
}
func (fakeContent) TypeRow(context.Context, int64) (sitemapbuild.TypeRow, bool, error) {
	return sitemapbuild.TypeRow{}, false, nil
}
func (fakeContent) TopicRow(context.Context, int64) (sitemapbuild.TopicRow, bool, error) {
	return sitemapbuild.TopicRow{}, false, nil
}

// memStore implements sitemapbuild.ObjectStore over an in-memory map.
type memStore struct {
	objects map[string][]byte
}

func (m *memStore) Write(_ context.Context, key string, data []byte) error {
	m.objects[key] = append([]byte(nil), data...)
	return nil
}
func (m *memStore) Read(_ context.Context, key string) ([]byte, error) {
	if b, ok := m.objects[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, sitemapbuild.ErrNotFound
}
func (m *memStore) Delete(_ context.Context, key string) error {
	delete(m.objects, key)
	return nil
}

// newRealService builds the real sitemapbuild.Service over a synthetic site +
// mobile domain whitelist and an in-memory store. manifests maps object keys to
// pre-seeded manifest JSON bodies (so AdminList reports Generated=true).
func newRealService(t *testing.T, manifests map[string]string) (*sitemapbuild.Service, *memStore) {
	t.Helper()
	store := &memStore{objects: map[string][]byte{}}
	for key, body := range manifests {
		store.objects[key] = []byte(body)
	}
	svc := sitemapbuild.New(
		urlrule.New(urlrule.DefaultConfig(), nil),
		&fakeDomains{
			rows: []seo.DomainRow{
				{Domain: "main.example", BindType: seo.BindTypeSite},
				{Domain: "m.example", BindType: seo.BindTypeMobile},
			},
			main: "main.example",
			site: "https://main.example",
		},
		fakeContent{},
		store,
		sitemapbuild.Config{},
	)
	return svc, store
}

// manifestFor returns a valid manifest JSON for the site domain, matching
// sitemapbuild.manifestJSON so AdminList decodes it as Generated=true.
func manifestFor(domain string) map[string]string {
	body, _ := json.Marshal(map[string]any{
		"domain":       domain,
		"generated_at": "2026-12-18 02:03:04",
		"url_count":    5,
		"shard_count":  1,
		"shards":       []string{"sitemaps/main.example/sitemap-1.xml"},
	})
	return map[string]string{sitemap.ManifestKey(domain): string(body)}
}

// --- synthetic trigger + actor helpers ---

type triggerCall struct {
	key     string
	adminID int64
}

// fakeTrigger is a synthetic Trigger recording every call and returning a
// fixed run / error (the "替身" proving the enqueue contract without a real
// schedule service).
type fakeTrigger struct {
	calls []triggerCall
	run   schedule.Run
	err   error
}

func (f *fakeTrigger) Trigger(_ context.Context, key string, adminID int64) (schedule.Run, error) {
	f.calls = append(f.calls, triggerCall{key: key, adminID: adminID})
	return f.run, f.err
}

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 1, f.set, f.err
}

func wildcardActor() fakeActor {
	return fakeActor{set: permissions.NewSet(permissions.Wildcard)}
}

func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("sitemaps: resolve failed")
}

// --- HTTP harness ---

func newRouter(api *SitemapsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSitemapsRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

func act(path, method string) permissions.Action {
	return permissions.Action{Path: path, Method: method}
}

func int64Ptr(v int64) *int64 { return &v }
