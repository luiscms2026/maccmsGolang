package sitemapbuild

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// --- synthetic providers (no database / network / credentials) ---

type fType struct {
	id   int64
	en   string
	name string
}

type fVod struct {
	id     int64
	typeID int64
	en     string
	name   string
}

type fTopic struct {
	id int64
	en string
}

// fakeDomains implements both sitemapbuild.DomainProvider and
// seometa.DomainProvider (identical method sets) over synthetic data.
type fakeDomains struct {
	rows       []seo.DomainRow
	mainDomain string
	siteURL    string
	err        error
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
	return f.mainDomain, nil
}

func (f *fakeDomains) SiteURL(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.siteURL, nil
}

// fakeContent implements sitemapbuild.ContentStore, seometa.ContentStore and
// seometa.SiteStore over synthetic rows. WalkTypes/WalkVods mirror the v11
// walkTable id-order cursor (the adapter already applied status=1 /
// recycled_at IS NULL / disabled-type exclusion).
type fakeContent struct {
	types  []fType
	vods   []fVod
	topics map[int64]fTopic
	// detail values for seometa.Detail (key "vod:42").
	details map[string]seometa.DetailValues
	site    seometa.SiteInfo
}

func newFakeContent() *fakeContent {
	return &fakeContent{topics: map[int64]fTopic{}, details: map[string]seometa.DetailValues{}}
}

// --- sitemapbuild.ContentStore ---

func (f *fakeContent) WalkTypes(_ context.Context, fn func(TypeRow) error) error {
	for _, t := range f.types {
		if err := fn(TypeRow{ID: t.id, EN: t.en}); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeContent) WalkVods(_ context.Context, typeID *int64, fn func(VodRow) error) error {
	for _, v := range f.vods {
		if typeID != nil && v.typeID != *typeID {
			continue
		}
		if err := fn(VodRow{ID: v.id, TypeID: v.typeID, EN: v.en}); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeContent) TypeRow(_ context.Context, id int64) (TypeRow, bool, error) {
	for _, t := range f.types {
		if t.id == id {
			return TypeRow{ID: t.id, EN: t.en}, true, nil
		}
	}
	return TypeRow{}, false, nil
}

func (f *fakeContent) TopicRow(_ context.Context, id int64) (TopicRow, bool, error) {
	t, ok := f.topics[id]
	if !ok {
		return TopicRow{}, false, nil
	}
	return TopicRow{ID: t.id, EN: t.en}, true, nil
}

// --- seometa.ContentStore ---

func (f *fakeContent) Type(_ context.Context, en string) (seometa.TypeInfo, bool, error) {
	for _, t := range f.types {
		if t.en == en {
			return seometa.TypeInfo{ID: t.id, Name: t.name}, true, nil
		}
	}
	return seometa.TypeInfo{}, false, nil
}

func (f *fakeContent) Detail(_ context.Context, kind string, id int64) (seometa.DetailValues, bool, error) {
	dv, ok := f.details[kind+":"+strconv.FormatInt(id, 10)]
	return dv, ok, nil
}

// --- seometa.SiteStore ---

func (f *fakeContent) Site(_ context.Context, _ *int64) (seometa.SiteInfo, error) {
	return f.site, nil
}

// memStore is an in-memory ObjectStore recording write order.
type memStore struct {
	objects map[string][]byte
	order   []string
}

func newMemStore() *memStore { return &memStore{objects: map[string][]byte{}} }

func (m *memStore) Write(_ context.Context, key string, data []byte) error {
	if _, ok := m.objects[key]; !ok {
		m.order = append(m.order, key)
	}
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

func (m *memStore) Read(_ context.Context, key string) ([]byte, error) {
	if b, ok := m.objects[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, ErrNotFound
}

func (m *memStore) Delete(_ context.Context, key string) error {
	delete(m.objects, key)
	return nil
}

// memAliasStore backs urlrule's id_mode=1 degradations (same shape as the
// seometa package tests use).
type memAliasStore struct {
	visibleEn map[urlrule.Kind]map[int64]string
}

func (m *memAliasStore) EnByID(_ context.Context, _ urlrule.Kind, _ int64) (string, error) {
	return "", urlrule.ErrNotFound
}

func (m *memAliasStore) IDByEn(_ context.Context, _ urlrule.Kind, _ string) (int64, error) {
	return 0, urlrule.ErrNotFound
}

func (m *memAliasStore) VisibleEnByID(_ context.Context, kind urlrule.Kind, id int64) (string, error) {
	if byID, ok := m.visibleEn[kind]; ok {
		if en, ok := byID[id]; ok {
			return en, nil
		}
	}
	return "", urlrule.ErrNotFound
}

func int64Ptr(v int64) *int64 { return &v }

// newHarness builds a Service over a real urlrule.Service (factory default
// config) with synthetic providers.
func newHarness(cfg urlrule.Config, domains *fakeDomains, content *fakeContent, store *memStore, buildCfg Config) *Service {
	urlRule := urlrule.New(cfg, &memAliasStore{visibleEn: map[urlrule.Kind]map[int64]string{
		urlrule.KindType: {5: "drama", 6: "action"},
	}})
	svc := New(urlRule, domains, content, store, buildCfg)
	svc.now = func() time.Time {
		return time.Date(2026, 12, 18, 2, 3, 4, 0, time.UTC)
	}
	return svc
}

// defaultScenario returns the shared synthetic fixture: main site + mobile +
// type + topic domains, two types, two vods, one topic.
func defaultScenario() (*fakeDomains, *fakeContent) {
	domains := &fakeDomains{
		rows: []seo.DomainRow{
			{Domain: "main.example", BindType: seo.BindTypeSite},
			{Domain: "m.example", BindType: seo.BindTypeMobile},
			{Domain: "type.example", BindType: seo.BindTypeType, BindID: int64Ptr(5)},
			{Domain: "topic.example", BindType: seo.BindTypeTopic, BindID: int64Ptr(9)},
		},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	content := newFakeContent()
	content.types = []fType{
		{id: 5, en: "drama", name: "喜剧"},
		{id: 6, en: "action", name: "动作"},
	}
	content.vods = []fVod{
		{id: 42, typeID: 5, en: "", name: "星际穿越"},
		{id: 43, typeID: 6, en: "", name: "疾速追杀"},
	}
	content.topics[9] = fTopic{id: 9, en: "topic-slug"}
	content.details["vod:42"] = seometa.DetailValues{Name: "星际穿越", TypeName: "喜剧", Year: "2014"}
	content.details["vod:43"] = seometa.DetailValues{Name: "疾速追杀", TypeName: "动作", Year: "2014"}
	content.site = seometa.SiteInfo{Name: "主站", Keywords: "kw", Description: "desc"}
	return domains, content
}

var locRe = regexp.MustCompile(`<loc>(.*?)</loc>`)

// extractLocs returns all <loc> values in a shard document, in order.
func extractLocs(xml string) []string {
	matches := locRe.FindAllStringSubmatch(xml, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

func countSubstr(s, sub string) int { return strings.Count(s, sub) }

// --- TestD05 domain entry ---

func TestD05(t *testing.T) {
	t.Run("G06/sitemap_loc_byte_identical_to_seo_meta_canonical", testD05G06)
	t.Run("mobile_excluded", testD05MobileExcluded)
	t.Run("type_topic_collected_per_domain", testD05TypeTopicPerDomain)
	t.Run("sharding_and_manifest_index", testD05ShardingManifestIndex)
	t.Run("stale_shard_cleanup", testD05StaleShardCleanup)
	t.Run("untrusted_scheme_skips_and_preserves_manifest", testD05UntrustedScheme)
	t.Run("dangling_type_topic_bind_skipped", testD05DanglingBind)
	t.Run("no_site_row_falls_back_to_main_domain", testD05NoSiteRowFallback)
}

// testD05G06 is the core acceptance: build the site-domain sitemap, then verify
// every <loc> is byte-identical to GET /api/seo/meta canonical for the same
// path (v11 UrlRuleAddressConsistencyHttpTest).
func testD05G06(t *testing.T) {
	domains, content := defaultScenario()
	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	summaries, err := svc.Build(context.Background())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(summaries) != 3 {
		t.Fatalf("summaries = %d, want 3 (site + type + topic; mobile excluded)", len(summaries))
	}

	// Build the seometa service over the SAME url_rule config + providers.
	urlRule := urlrule.New(urlrule.DefaultConfig(), &memAliasStore{visibleEn: map[urlrule.Kind]map[int64]string{
		urlrule.KindType: {5: "drama", 6: "action"},
	}})
	metaSvc := seometa.New(urlRule, content, content, domains, seometa.DefaultTemplates(),
		seometa.Langs{Enabled: []string{"zh-Hans"}, Default: "zh-Hans"})

	shard := string(store.objects[sitemap.ShardKey("main.example", 1)])
	locs := extractLocs(shard)
	if len(locs) != 5 {
		t.Fatalf("site sitemap <loc> count = %d, want 5 (home + 2 types + 2 vods)", len(locs))
	}

	for _, loc := range locs {
		path := strings.TrimPrefix(loc, "https://main.example")
		if path == "" {
			path = "/"
		}
		meta, err := metaSvc.Meta(context.Background(), path, nil)
		if err != nil {
			t.Fatalf("Meta(%q): %v", path, err)
		}
		if meta.Canonical != loc {
			t.Fatalf("sitemap <loc> %q != seo/meta canonical %q (path %q)", loc, meta.Canonical, path)
		}
	}
}

// testD05MobileExcluded pins 取舍 7: a bind_type=mobile domain never
// participates — no summary, no manifest, no shard, no index.
func testD05MobileExcluded(t *testing.T) {
	domains, content := defaultScenario()
	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	summaries, err := svc.Build(context.Background())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, s := range summaries {
		if s.Domain == "m.example" {
			t.Fatalf("mobile domain produced a summary: %+v", s)
		}
	}
	for key := range store.objects {
		if strings.Contains(key, "m.example") {
			t.Fatalf("mobile domain produced an artifact: %q", key)
		}
	}
}

// testD05TypeTopicPerDomain pins the type/topic per-domain collection: a
// type-bind domain collects only the bound type page + that type's vods; a
// topic-bind domain collects only the bound topic page.
func testD05TypeTopicPerDomain(t *testing.T) {
	domains, content := defaultScenario()
	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("Build: %v", err)
	}

	typeLocs := extractLocs(string(store.objects[sitemap.ShardKey("type.example", 1)]))
	wantType := []string{
		"https://type.example/type/5.html",
		"https://type.example/vod/42.html",
	}
	if len(typeLocs) != 2 {
		t.Fatalf("type domain <loc> = %v, want %v", typeLocs, wantType)
	}
	for i := range wantType {
		if typeLocs[i] != wantType[i] {
			t.Fatalf("type domain <loc>[%d] = %q, want %q", i, typeLocs[i], wantType[i])
		}
	}

	topicLocs := extractLocs(string(store.objects[sitemap.ShardKey("topic.example", 1)]))
	if len(topicLocs) != 1 || topicLocs[0] != "https://topic.example/topic/9.html" {
		t.Fatalf("topic domain <loc> = %v, want [https://topic.example/topic/9.html]", topicLocs)
	}

	// 反例：type domain 不得包含其它分类的影片（vod 43 属 type 6）。
	joined := strings.Join(typeLocs, "\n")
	if strings.Contains(joined, "/vod/43.html") {
		t.Fatalf("type domain leaked another type's vod: %v", typeLocs)
	}
}

// testD05ShardingManifestIndex pins the shard ceilings + manifest + index:
// 12 URLs at limit 5 → 3 shards, manifest url_count/shard_count/shards correct,
// index <sitemap> count equals shard count, no stray 4th shard.
func testD05ShardingManifestIndex(t *testing.T) {
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "shard.example", BindType: seo.BindTypeSite}},
		mainDomain: "shard.example",
		siteURL:    "https://shard.example",
	}
	content := newFakeContent()
	content.types = []fType{{id: 1, en: "t", name: "分类"}}
	for i := int64(1); i <= 10; i++ {
		content.vods = append(content.vods, fVod{id: i, typeID: 1})
	}
	content.site = seometa.SiteInfo{Name: "主站"}

	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{URLLimit: 5})

	summaries, err := svc.Build(context.Background())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(summaries) != 1 || summaries[0].ShardCount != 3 || summaries[0].URLCount != 12 {
		t.Fatalf("summary = %+v, want shard_count=3 url_count=12", summaries)
	}

	manifest := string(store.objects[sitemap.ManifestKey("shard.example")])
	if !strings.Contains(manifest, `"url_count":12`) || !strings.Contains(manifest, `"shard_count":3`) {
		t.Fatalf("manifest = %s", manifest)
	}
	if !strings.Contains(manifest, `"shards":["sitemaps/shard.example/sitemap-1.xml","sitemaps/shard.example/sitemap-2.xml","sitemaps/shard.example/sitemap-3.xml"]`) {
		t.Fatalf("manifest shards = %s", manifest)
	}

	index := string(store.objects[sitemap.IndexKey("shard.example")])
	if got := countSubstr(index, "<sitemap>"); got != 3 {
		t.Fatalf("index <sitemap> count = %d, want 3", got)
	}
	if !strings.Contains(index, "<loc>/sitemaps/shard.example/sitemap-1.xml</loc>") {
		t.Fatalf("index missing shard-1 loc: %s", index)
	}
	// 无多余第 4 个分片。
	if _, ok := store.objects[sitemap.ShardKey("shard.example", 4)]; ok {
		t.Fatalf("unexpected 4th shard written")
	}
}

// testD05StaleShardCleanup pins the idempotency/cleanup: after shrinking from
// 3 shards to 1, the old shard-2/shard-3 files are physically deleted.
func testD05StaleShardCleanup(t *testing.T) {
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "shrink.example", BindType: seo.BindTypeSite}},
		mainDomain: "shrink.example",
		siteURL:    "https://shrink.example",
	}
	content := newFakeContent()
	content.types = []fType{{id: 1, en: "t", name: "分类"}}
	for i := int64(1); i <= 10; i++ {
		content.vods = append(content.vods, fVod{id: i, typeID: 1})
	}
	content.site = seometa.SiteInfo{Name: "主站"}

	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{URLLimit: 5})

	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if _, ok := store.objects[sitemap.ShardKey("shrink.example", 3)]; !ok {
		t.Fatalf("expected shard-3 after first build")
	}

	// Shrink to 2 vods → 1 home + 1 type + 2 vods = 4 URLs → 1 shard.
	content.vods = content.vods[:2]
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("second Build: %v", err)
	}

	if _, ok := store.objects[sitemap.ShardKey("shrink.example", 1)]; !ok {
		t.Fatalf("shard-1 must survive")
	}
	if _, ok := store.objects[sitemap.ShardKey("shrink.example", 2)]; ok {
		t.Fatalf("stale shard-2 not deleted")
	}
	if _, ok := store.objects[sitemap.ShardKey("shrink.example", 3)]; ok {
		t.Fatalf("stale shard-3 not deleted")
	}
}

// testD05UntrustedScheme pins 独立审核第二轮 P1 返工: site.url contradicting
// the domain-table site row → scheme untrusted → skip this domain, keep the
// previous manifest byte-for-byte.
func testD05UntrustedScheme(t *testing.T) {
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "guard.example", BindType: seo.BindTypeSite}},
		mainDomain: "guard.example",
		siteURL:    "https://guard.example",
	}
	content := newFakeContent()
	content.types = []fType{{id: 1, en: "t", name: "分类"}}
	content.vods = []fVod{{id: 1, typeID: 1}}
	content.site = seometa.SiteInfo{Name: "主站"}

	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{URLLimit: 5})

	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	manifest1 := store.objects[sitemap.ManifestKey("guard.example")]

	// site.url now points at a different host while the domain-table site row
	// still says guard.example → two independent sources contradict.
	domains.siteURL = "https://mismatched.example"
	domains.mainDomain = "mismatched.example"
	content.vods = append(content.vods, fVod{id: 2, typeID: 1})

	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("second Build: %v", err)
	}
	manifest2 := store.objects[sitemap.ManifestKey("guard.example")]
	if string(manifest2) != string(manifest1) {
		t.Fatalf("untrusted scheme overwrote manifest:\nbefore=%s\nafter=%s", manifest1, manifest2)
	}
}

// testD05DanglingBind pins 14A 审核遗留第 1 条: a type/topic bind whose target
// no longer exists is skipped for this run, not an error.
func testD05DanglingBind(t *testing.T) {
	domains := &fakeDomains{
		rows: []seo.DomainRow{
			{Domain: "main.example", BindType: seo.BindTypeSite},
			{Domain: "ghost-type.example", BindType: seo.BindTypeType, BindID: int64Ptr(999)},
			{Domain: "ghost-topic.example", BindType: seo.BindTypeTopic, BindID: int64Ptr(999)},
		},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	content := newFakeContent()
	content.types = []fType{{id: 1, en: "t", name: "分类"}}
	content.site = seometa.SiteInfo{Name: "主站"}

	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	summaries, err := svc.Build(context.Background())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Domain != "main.example" {
		t.Fatalf("summaries = %+v, want only main.example (dangling binds skipped)", summaries)
	}
	for _, d := range []string{"ghost-type.example", "ghost-topic.example"} {
		if _, ok := store.objects[sitemap.ManifestKey(d)]; ok {
			t.Fatalf("dangling-bind domain %q produced a manifest", d)
		}
	}
}

// testD05NoSiteRowFallback pins resolveTargets' fallback: no bind_type=site
// row → the canonical main domain is the single site-level target.
func testD05NoSiteRowFallback(t *testing.T) {
	domains := &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "m.example", BindType: seo.BindTypeMobile}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
	content := newFakeContent()
	content.types = []fType{{id: 1, en: "t", name: "分类"}}
	content.site = seometa.SiteInfo{Name: "主站"}

	store := newMemStore()
	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	summaries, err := svc.Build(context.Background())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Domain != "main.example" {
		t.Fatalf("summaries = %+v, want fallback to main.example", summaries)
	}
	locs := extractLocs(string(store.objects[sitemap.ShardKey("main.example", 1)]))
	if len(locs) != 2 || locs[0] != "https://main.example/" {
		t.Fatalf("fallback domain <loc> = %v, want [https://main.example/ ...]", locs)
	}
}

// --- pure helpers ---

func TestPrefixInstallDir(t *testing.T) {
	tests := []struct {
		path, dir, want string
	}{
		{"/vod/1.html", "", "/vod/1.html"},
		{"/vod/1.html", "/", "/vod/1.html"},
		{"/vod/1.html", "/sub/", "/sub/vod/1.html"},
		{"https://a.test/x", "/sub/", "https://a.test/x"},
		{"//cdn.test/x", "/sub/", "//cdn.test/x"},
		{"vod/1.html", "/sub/", "vod/1.html"},
		{"/sub/vod/1.html", "/sub/", "/sub/vod/1.html"}, // already prefixed
	}
	for _, tt := range tests {
		if got := prefixInstallDir(tt.path, tt.dir); got != tt.want {
			t.Fatalf("prefixInstallDir(%q, %q) = %q, want %q", tt.path, tt.dir, got, tt.want)
		}
	}
}

func TestXMLEscape(t *testing.T) {
	if got := xmlEscape(`<>&"'`); got != "&lt;&gt;&amp;&quot;&apos;" {
		t.Fatalf("xmlEscape = %q", got)
	}
}

// TestReadManifestScalarDegrades pins v11 readManifest's is_array gate: a
// manifest.json holding a scalar (e.g. bare number) is "not generated", never
// a 500, and the next build simply regenerates over it.
func TestReadManifestScalarDegrades(t *testing.T) {
	domains, content := defaultScenario()
	store := newMemStore()
	store.objects[sitemap.ManifestKey("main.example")] = []byte("999")

	svc := newHarness(urlrule.DefaultConfig(), domains, content, store, Config{})

	items, err := svc.AdminList(context.Background())
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	// main.example is the first target (site row first).
	if len(items) == 0 || items[0].Generated {
		t.Fatalf("scalar manifest should degrade to generated=false, items=%+v", items)
	}

	// A subsequent build regenerates over the scalar manifest without error.
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatalf("Build over scalar manifest: %v", err)
	}
	m := string(store.objects[sitemap.ManifestKey("main.example")])
	if !strings.Contains(m, `"url_count":5`) {
		t.Fatalf("regenerated manifest = %s, want url_count 5", m)
	}
}

// TestManifestFieldOrder pins the JSON key order (v11 json_encode field order),
// so the manifest shape is stable for consumers.
func TestManifestFieldOrder(t *testing.T) {
	b, err := json.Marshal(manifestJSON{Domain: "d", GeneratedAt: "g", URLCount: 1, ShardCount: 2, Shards: []string{"s"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	want := `{"domain":"d","generated_at":"g","url_count":1,"shard_count":2,"shards":["s"]}`
	if got != want {
		t.Fatalf("manifest = %q, want %q", got, want)
	}
}
