package staticbuild

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// TestD05 is the D05 domain acceptance entry for the static:build command slice
// (docs/AGENTS.md requires a real TestDxx entry per slice; run with
// `go test ./service/jobs/static-build/... -run '^TestD05$' -count=1 -v`). It
// exercises the real Service + real GormStore (SQLite type/vod/config tables)
// — not the in-memory content/config fakes — so a `-run '^TestD05$'` run is
// never empty and proves the command is the "real handler", not a stub. The
// object-storage sink and the SEO metadata renderer are the two boundaries the
// integrator wires to `s3` and `*seometa.Service`; here they are synthetic
// (in-memory / path-derived), which is the same split the sibling sitemapbuild
// package uses. It locks the v11 StaticBuildTest acceptance:
//
//  1. an invalid scope is a visible failure;
//  2. config.static.enabled=false rejects the run with no artifacts;
//  3. home/type/vod each generate a correct artifact (path + meta);
//  4. status=0 type/vod rows are excluded (visibility red line);
//  5. recycled_at non-null vod rows are excluded;
//  6. --limit is a hard cap;
//  7. re-runs are idempotent and a shrunken limit cleans up stale artifacts;
//  8. interruption writes complete artifacts but no manifest, and the next
//     complete run converges.
func TestD05(t *testing.T) {
	t.Run("G/invalid_scope_rejected", testD05InvalidScope)
	t.Run("G/disabled_rejects_no_artifacts", testD05Disabled)
	t.Run("G/home_type_vod_generate", testD05ScopesGenerate)
	t.Run("G/type_status0_skipped", testD05TypeStatusFilter)
	t.Run("G/vod_status0_skipped", testD05VodStatusFilter)
	t.Run("G/vod_recycled_skipped", testD05VodRecycledFilter)
	t.Run("G/limit_hard_cap", testD05LimitCap)
	t.Run("G/idempotent_and_stale_cleanup", testD05Idempotent)
	t.Run("G/interruption", testD05Interruption)
	t.Run("G/real_seometa_path_meta_consistency", testD05RealSeoMetaConsistency)
}

// newD05Harness builds the real-handler assembly: real GormStore over SQLite
// (content + config) + synthetic domain/meta/object-store boundaries. The
// service clock is pinned so generated_at is deterministic.
func newD05Harness(t *testing.T, domain string) (*Service, *GormStore, *memStore, *gorm.DB) {
	t.Helper()
	db := openDB(t)
	store := NewGormStore(db)
	obj := newMemStore()
	svc := New(defaultURLRule(), &fakeDomains{mainDomain: domain}, store,
		&fakeMeta{domain: "https://" + domain}, obj, store)
	svc.now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }
	return svc, store, obj, db
}

func testD05InvalidScope(t *testing.T) {
	svc, _, _, _ := newD05Harness(t, "main.example")
	if _, err := svc.Build(context.Background(), "all", 10, nil); err == nil {
		t.Fatal("Build(scope=all) err = nil, want invalid-scope error")
	}
}

func testD05Disabled(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedVod(t, db, 1, 0, 1, "", "")
	// enabled not seeded → default false.
	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err == nil {
		t.Fatal("Build(disabled) err = nil, want disabled error")
	}
	if len(obj.objects) != 0 {
		t.Fatalf("disabled run wrote %d objects, want 0", len(obj.objects))
	}
}

func testD05ScopesGenerate(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "drama")
	seedVod(t, db, 42, 5, 1, "", "")

	if _, err := svc.Build(context.Background(), ScopeHome, 1, nil); err != nil {
		t.Fatalf("Build(home): %v", err)
	}
	if _, err := svc.Build(context.Background(), ScopeType, 10, nil); err != nil {
		t.Fatalf("Build(type): %v", err)
	}
	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != nil {
		t.Fatalf("Build(vod): %v", err)
	}

	if path, canonical := decodeArtifactMeta(t, obj, "static/main.example/home/index.json"); path != "/" || canonical != "https://main.example/" {
		t.Fatalf("home path=%q canonical=%q", path, canonical)
	}
	if path, canonical := decodeArtifactMeta(t, obj, "static/main.example/type/5.json"); path != "/type/5.html" || canonical != "https://main.example/type/5.html" {
		t.Fatalf("type path=%q canonical=%q", path, canonical)
	}
	if path, canonical := decodeArtifactMeta(t, obj, "static/main.example/vod/42.json"); path != "/vod/42.html" || canonical != "https://main.example/vod/42.html" {
		t.Fatalf("vod path=%q canonical=%q", path, canonical)
	}

	var m manifestJSON
	if err := json.Unmarshal(obj.objects["static/main.example/vod/manifest.json"], &m); err != nil {
		t.Fatalf("vod manifest decode: %v", err)
	}
	if m.Count != 1 || len(m.Keys) != 1 || m.Keys[0] != "static/main.example/vod/42.json" {
		t.Fatalf("vod manifest = %+v", m)
	}
}

func testD05TypeStatusFilter(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 1, 0, 1, "visible")
	seedType(t, db, 2, 0, 0, "hidden")

	if _, err := svc.Build(context.Background(), ScopeType, 10, nil); err != nil {
		t.Fatalf("Build(type): %v", err)
	}
	if _, ok := obj.objects["static/main.example/type/1.json"]; !ok {
		t.Fatal("visible type artifact missing")
	}
	if _, ok := obj.objects["static/main.example/type/2.json"]; ok {
		t.Fatal("hidden (status=0) type artifact written")
	}
	var m manifestJSON
	_ = json.Unmarshal(obj.objects["static/main.example/type/manifest.json"], &m)
	if m.Count != 1 || len(m.Keys) != 1 || m.Keys[0] != "static/main.example/type/1.json" {
		t.Fatalf("type manifest = %+v", m)
	}
}

func testD05VodStatusFilter(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "t")
	seedVod(t, db, 1, 5, 1, "", "")
	seedVod(t, db, 2, 5, 0, "", "")

	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != nil {
		t.Fatalf("Build(vod): %v", err)
	}
	if _, ok := obj.objects["static/main.example/vod/1.json"]; !ok {
		t.Fatal("visible vod artifact missing")
	}
	if _, ok := obj.objects["static/main.example/vod/2.json"]; ok {
		t.Fatal("hidden (status=0) vod artifact written")
	}
}

func testD05VodRecycledFilter(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "t")
	seedVod(t, db, 1, 5, 1, "", "")
	seedVod(t, db, 2, 5, 1, "", "2026-12-20 00:00:00")

	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != nil {
		t.Fatalf("Build(vod): %v", err)
	}
	if _, ok := obj.objects["static/main.example/vod/1.json"]; !ok {
		t.Fatal("visible vod artifact missing")
	}
	if _, ok := obj.objects["static/main.example/vod/2.json"]; ok {
		t.Fatal("recycled vod artifact written")
	}
}

func testD05LimitCap(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "t")
	for i := int64(1); i <= 8; i++ {
		seedVod(t, db, i, 5, 1, "", "")
	}

	res, err := svc.Build(context.Background(), ScopeVod, 3, nil)
	if err != nil {
		t.Fatalf("Build(limit=3): %v", err)
	}
	if res.Generated != 3 {
		t.Fatalf("generated = %d, want 3", res.Generated)
	}
	for i := int64(1); i <= 3; i++ {
		if _, ok := obj.objects["static/main.example/vod/"+itoa(int(i))+".json"]; !ok {
			t.Fatalf("vod/%d.json missing", i)
		}
	}
	if _, ok := obj.objects["static/main.example/vod/4.json"]; ok {
		t.Fatal("vod/4.json written despite limit=3")
	}
}

func testD05Idempotent(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "t")
	for i := int64(1); i <= 6; i++ {
		seedVod(t, db, i, 5, 1, "", "")
	}

	if _, err := svc.Build(context.Background(), ScopeVod, 4, nil); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	m1 := append([]byte(nil), obj.objects["static/main.example/vod/manifest.json"]...)

	if _, err := svc.Build(context.Background(), ScopeVod, 4, nil); err != nil {
		t.Fatalf("second Build: %v", err)
	}
	if string(obj.objects["static/main.example/vod/manifest.json"]) != string(m1) {
		t.Fatal("idempotent re-run changed manifest")
	}

	if _, err := svc.Build(context.Background(), ScopeVod, 2, nil); err != nil {
		t.Fatalf("third Build: %v", err)
	}
	for _, key := range []string{"static/main.example/vod/3.json", "static/main.example/vod/4.json"} {
		if _, ok := obj.objects[key]; ok {
			t.Fatalf("stale key %q not deleted", key)
		}
	}
}

// ——— real seometa.Service path ↔ meta.canonical consistency (G06) ———
//
// The v11 acceptance pins that an artifact's top-level `path` field and its
// `meta.canonical` are byte-identical for the same content (阶段 19 批次四
// 验收返工). This test proves it through the REAL *seometa.Service renderer
// (not the synthetic fakeMeta): both the artifact path (built here via
// urlrule.Build) and the canonical (built inside seometa.Meta via the same
// url_rule config) must agree.

// aliasStore backs urlrule's id_mode=0 reverse resolution (the numeric {en}
// → real slug lookup) for the real seometa.Service.
type aliasStore struct {
	visibleEn map[urlrule.Kind]map[int64]string
}

func (a *aliasStore) EnByID(_ context.Context, _ urlrule.Kind, _ int64) (string, error) {
	return "", urlrule.ErrNotFound
}
func (a *aliasStore) IDByEn(_ context.Context, _ urlrule.Kind, _ string) (int64, error) {
	return 0, urlrule.ErrNotFound
}
func (a *aliasStore) VisibleEnByID(_ context.Context, kind urlrule.Kind, id int64) (string, error) {
	if byID, ok := a.visibleEn[kind]; ok {
		if en, ok := byID[id]; ok {
			return en, nil
		}
	}
	return "", urlrule.ErrNotFound
}

// seoDomains implements seometa.DomainProvider (Rows/MainDomain/SiteURL).
type seoDomains struct {
	rows       []seo.DomainRow
	mainDomain string
	siteURL    string
}

func (d *seoDomains) Rows(context.Context) ([]seo.DomainRow, error) { return d.rows, nil }
func (d *seoDomains) MainDomain(context.Context) (string, error)    { return d.mainDomain, nil }
func (d *seoDomains) SiteURL(context.Context) (string, error)       { return d.siteURL, nil }

// seoSiteStore implements seometa.SiteStore.
type seoSiteStore struct{ info seometa.SiteInfo }

func (s *seoSiteStore) Site(context.Context, *int64) (seometa.SiteInfo, error) { return s.info, nil }

// seoContentStore implements seometa.ContentStore (Type/Detail lookups).
type seoContentStore struct {
	types   map[string]seometa.TypeInfo
	details map[string]seometa.DetailValues
}

func (c *seoContentStore) Type(_ context.Context, en string) (seometa.TypeInfo, bool, error) {
	ti, ok := c.types[en]
	return ti, ok, nil
}
func (c *seoContentStore) Detail(_ context.Context, kind string, id int64) (seometa.DetailValues, bool, error) {
	dv, ok := c.details[kind+":"+strconv.FormatInt(id, 10)]
	return dv, ok, nil
}

func testD05RealSeoMetaConsistency(t *testing.T) {
	urlRule := urlrule.New(urlrule.DefaultConfig(), &aliasStore{visibleEn: map[urlrule.Kind]map[int64]string{
		urlrule.KindType: {5: "drama"},
	}})
	domains := &seoDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	content := &seoContentStore{
		types:   map[string]seometa.TypeInfo{"drama": {ID: 5, Name: "drama"}},
		details: map[string]seometa.DetailValues{"vod:42": {Name: "星际穿越", TypeName: "drama", Year: "2014"}},
	}
	metaSvc := seometa.New(urlRule, &seoSiteStore{info: seometa.SiteInfo{Name: "主站"}}, content, domains,
		seometa.DefaultTemplates(), seometa.Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	db := openDB(t)
	store := NewGormStore(db)
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "drama")
	seedVod(t, db, 42, 5, 1, "", "")

	obj := newMemStore()
	// staticbuild's DomainProvider: the same site row + main domain.
	svc := New(urlRule, &fakeDomains{rows: domains.rows, mainDomain: domains.mainDomain}, store, metaSvc, obj, store)
	svc.now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }

	if _, err := svc.Build(context.Background(), ScopeType, 10, nil); err != nil {
		t.Fatalf("Build(type): %v", err)
	}
	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != nil {
		t.Fatalf("Build(vod): %v", err)
	}

	for _, key := range []string{"static/main.example/type/5.json", "static/main.example/vod/42.json"} {
		path, canonical := decodeArtifactMeta(t, obj, key)
		if !strings.HasSuffix(canonical, path) {
			t.Fatalf("%s: canonical %q does not end with path %q", key, canonical, path)
		}
	}
}

func testD05Interruption(t *testing.T) {
	svc, _, obj, db := newD05Harness(t, "main.example")
	seedConfig(t, db, "enabled", `true`)
	seedType(t, db, 5, 0, 1, "t")
	for i := int64(1); i <= 6; i++ {
		seedVod(t, db, i, 5, 1, "", "")
	}

	calls := 0
	shouldStop := func() bool { calls++; return calls > 2 }

	res, err := svc.Build(context.Background(), ScopeVod, 6, shouldStop)
	if err != nil {
		t.Fatalf("Build(interrupted): %v", err)
	}
	if !res.Interrupted || res.Generated != 2 {
		t.Fatalf("Build(interrupted) = %+v", res)
	}
	if _, ok := obj.objects["static/main.example/vod/manifest.json"]; ok {
		t.Fatal("interrupted run wrote manifest")
	}

	res2, err := svc.Build(context.Background(), ScopeVod, 6, nil)
	if err != nil {
		t.Fatalf("complete Build: %v", err)
	}
	if res2.Interrupted || res2.Generated != 6 {
		t.Fatalf("complete Build = %+v", res2)
	}
	var m manifestJSON
	_ = json.Unmarshal(obj.objects["static/main.example/vod/manifest.json"], &m)
	if m.Count != 6 {
		t.Fatalf("complete manifest count = %d, want 6", m.Count)
	}
}
