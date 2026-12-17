package rssfeed

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rss"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// --- fakes ---

type fakeConfig struct {
	siteName        string
	siteDescription string
	defaultLang     string
	installDir      string
}

func (f *fakeConfig) SiteName(context.Context) (string, error)        { return f.siteName, nil }
func (f *fakeConfig) SiteDescription(context.Context) (string, error) { return f.siteDescription, nil }
func (f *fakeConfig) DefaultLang(context.Context) (string, error)     { return f.defaultLang, nil }
func (f *fakeConfig) InstallDir(context.Context) (string, error)      { return f.installDir, nil }

type fakeSites struct {
	rows map[int64]*Site
}

func (f *fakeSites) Find(_ context.Context, id int64) (*Site, error) {
	s, ok := f.rows[id]
	if !ok {
		return nil, nil
	}
	return s, nil
}

type fakeDomains struct {
	rows       []seo.DomainRow
	mainDomain string
	siteURL    string
}

func (f *fakeDomains) Rows(context.Context) ([]seo.DomainRow, error) { return f.rows, nil }
func (f *fakeDomains) MainDomain(context.Context) (string, error)    { return f.mainDomain, nil }
func (f *fakeDomains) SiteURL(context.Context) (string, error)       { return f.siteURL, nil }

type fakeFeeder struct {
	mu    sync.Mutex
	calls int
	rows  map[urlrule.Kind][]FeedRow
}

func (f *fakeFeeder) Feed(_ context.Context, kind urlrule.Kind, _ []int64) ([]FeedRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.rows[kind], nil
}

func (f *fakeFeeder) callsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeCache struct {
	mu sync.Mutex
	m  map[string]string
}

func newFakeCache() *fakeCache { return &fakeCache{m: map[string]string{}} }

func (f *fakeCache) Get(_ context.Context, key string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.m[key]
	return v, ok, nil
}

func (f *fakeCache) Put(_ context.Context, key, value string, _ []string, _ time.Duration, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[key] = value
	return nil
}

func (f *fakeCache) entries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.m)
}

type fakeMapSites struct {
	fn func(mapDir string, currentSiteID *int64) (int64, error)
}

func (f *fakeMapSites) ResolveSite(_ context.Context, mapDir string, currentSiteID *int64) (int64, error) {
	return f.fn(mapDir, currentSiteID)
}

type fakeCacheCtx struct {
	versions []string
	hidden   []int64
}

func (f *fakeCacheCtx) Versions(context.Context) ([]string, error)     { return f.versions, nil }
func (f *fakeCacheCtx) HiddenTypeIDs(context.Context) ([]int64, error) { return f.hidden, nil }

// --- helpers ---

func testConfig() *fakeConfig {
	return &fakeConfig{
		siteName:        "测试站",
		siteDescription: "测试描述",
		defaultLang:     "zh-Hans",
		installDir:      "/",
	}
}

func trustedDomains() *fakeDomains {
	id := int64(1)
	return &fakeDomains{
		rows:       []seo.DomainRow{{Domain: "main.example", BindType: seo.BindTypeSite, BindID: &id}},
		mainDomain: "main.example",
		siteURL:    "https://main.example",
	}
}

func testSvc(t *testing.T, cfg Config) *Service {
	t.Helper()
	if cfg.URLRule == nil {
		cfg.URLRule = urlrule.New(urlrule.DefaultConfig(), nil)
	}
	if cfg.Config == nil {
		cfg.Config = testConfig()
	}
	if cfg.Policy == (cachepolicy.Policy{}) {
		cfg.Policy = cachepolicy.New(cachepolicy.Config{Enabled: true, TTLHome: 3600})
	}
	svc := New(cfg)
	svc.now = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }
	return svc
}

func vodRow() FeedRow {
	return FeedRow{
		ID: 42, En: "the-movie", Name: "电影", Remarks: "2024", Content: "<p>剧情</p>",
		Pic: "https://img.example/42.jpg", Hits: 100, TypeID: 7, TypeName: "动作", TypeEn: "action",
		UpdatedAt: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func artRow() FeedRow {
	return FeedRow{
		ID: 8, En: "the-art", Name: "文章", Remarks: "", Content: "正文",
		Pic: "https://img.example/8.jpg", TypeID: 3, TypeEn: "news",
		UpdatedAt: time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC),
	}
}

// --- TestD05 acceptance entry ---

func TestD05(t *testing.T) {
	ctx := context.Background()

	t.Run("A3/index_is_rss2_0", func(t *testing.T) {
		svc := testSvc(t, Config{
			Domains: trustedDomains(),
			Feeder:  &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {vodRow()}, urlrule.KindArt: {artRow()}}},
		})
		xml, err := svc.Feed(ctx, "index", "", nil, "main.example")
		if err != nil {
			t.Fatalf("Feed(index) error = %v", err)
		}
		if !strings.HasPrefix(xml, `<?xml version="1.0" encoding="UTF-8"?>`) {
			t.Fatalf("missing XML declaration: %q", xml[:min(60, len(xml))])
		}
		if !strings.Contains(xml, `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">`) {
			t.Fatalf("index root is not RSS 2.0: %q", xml[:min(200, len(xml))])
		}
		if !strings.Contains(xml, `<channel>`) || !strings.Contains(xml, `</channel>`) {
			t.Fatalf("index missing channel")
		}
		if !strings.Contains(xml, `<language>zh-cn</language>`) {
			t.Fatalf("index missing language zh-cn")
		}
		if !strings.Contains(xml, `<generator>Rss Powered By main.example</generator>`) {
			t.Fatalf("index missing generator host")
		}
		if !strings.Contains(xml, `<link>https://main.example</link>`) {
			t.Fatalf("index missing base link")
		}
		if !strings.Contains(xml, `<item>`) || !strings.Contains(xml, `</item>`) {
			t.Fatalf("index missing item entries")
		}
		if !strings.Contains(xml, `<link>https://main.example/vod/42.html</link>`) {
			t.Fatalf("index item link is not absolute (base + url_rule): %q", xml)
		}
		if strings.Contains(xml, `<urlset`) {
			t.Fatalf("index must not be a urlset")
		}
	})

	t.Run("A3/google_is_urlset_with_image_video_namespaces", func(t *testing.T) {
		svc := testSvc(t, Config{
			Domains: trustedDomains(),
			Feeder:  &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {vodRow()}}},
		})
		xml, err := svc.Feed(ctx, "google", "", nil, "main.example")
		if err != nil {
			t.Fatalf("Feed(google) error = %v", err)
		}
		want := `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"` +
			` xmlns:image="http://www.google.com/schemas/sitemap-image/1.1"` +
			` xmlns:video="http://www.google.com/schemas/sitemap-video/1.1">`
		if !strings.Contains(xml, want) {
			t.Fatalf("google urlset missing image/video namespaces: %q", xml[:min(300, len(xml))])
		}
		if !strings.Contains(xml, `<image:image>`) || !strings.Contains(xml, `<image:loc>https://img.example/42.jpg</image:loc>`) {
			t.Fatalf("google missing image:image block")
		}
		if !strings.Contains(xml, `<video:video>`) || !strings.Contains(xml, `<video:title>电影</video:title>`) {
			t.Fatalf("google missing video:video block for vod")
		}
		if !strings.Contains(xml, `<video:view_count>100</video:view_count>`) {
			t.Fatalf("google missing video:view_count")
		}
	})

	t.Run("C/illegal_variant_is_404", func(t *testing.T) {
		svc := testSvc(t, Config{Domains: trustedDomains()})
		for _, v := range []string{"nope", "unknown.xml", "INDEX", "", "google.xml.xml"} {
			if _, err := svc.Feed(ctx, v, "", nil, ""); !errors.Is(err, ErrNotFound) || Code(err) != CodeNotFound {
				t.Fatalf("Feed(%q) err = %v code=%q, want ErrNotFound", v, err, Code(err))
			}
		}
	})

	t.Run("C/map_zero_or_ambiguous_site_is_404", func(t *testing.T) {
		svc := testSvc(t, Config{
			Domains: trustedDomains(),
			MapSites: NewMapSiteAdapter(rss.New(rss.NewMemoryStore(
				rss.SiteRow{ID: 1, MapDir: "shared"},
				rss.SiteRow{ID: 2, MapDir: "shared"},
			))),
		})
		// zero matches
		if _, err := svc.Feed(ctx, "index", "missing", nil, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("map zero-match err = %v, want ErrNotFound", err)
		}
		// ambiguous (two sites share the directory, no trusted current site)
		if _, err := svc.Feed(ctx, "index", "shared", nil, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("map ambiguous err = %v, want ErrNotFound", err)
		}
		// malformed directory
		if _, err := svc.Feed(ctx, "index", "a/b", nil, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("map malformed err = %v, want ErrNotFound", err)
		}
	})

	t.Run("C/map_unique_site_resolves", func(t *testing.T) {
		site3 := int64(3)
		svc := testSvc(t, Config{
			Domains: &fakeDomains{
				rows:       []seo.DomainRow{{Domain: "sub.example", BindType: seo.BindTypeSite, BindID: &site3}},
				mainDomain: "sub.example",
				siteURL:    "https://sub.example",
			},
			Sites:  &fakeSites{rows: map[int64]*Site{3: {Name: "分站", Description: "分站描述"}}},
			Feeder: &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {vodRow()}}},
			MapSites: NewMapSiteAdapter(rss.New(rss.NewMemoryStore(
				rss.SiteRow{ID: 3, MapDir: "sub"},
			))),
		})
		xml, err := svc.Feed(ctx, "index", "sub", nil, "main.example")
		if err != nil {
			t.Fatalf("map unique Feed error = %v", err)
		}
		if !strings.Contains(xml, `<title>分站</title>`) {
			t.Fatalf("map-unique feed did not use the resolved site name: %q", xml[:min(200, len(xml))])
		}
	})

	t.Run("C/site_not_found_is_404", func(t *testing.T) {
		svc := testSvc(t, Config{
			Domains: trustedDomains(),
			Sites:   &fakeSites{rows: map[int64]*Site{}},
		})
		missing := int64(999)
		if _, err := svc.Feed(ctx, "index", "", &missing, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing site err = %v, want ErrNotFound", err)
		}
	})

	t.Run("C/untrusted_protocol_is_404", func(t *testing.T) {
		// site.url unset → canonicalScheme() is null for the default site.
		unset := &fakeDomains{
			rows:       []seo.DomainRow{{Domain: "registered.example", BindType: seo.BindTypeSite}},
			mainDomain: "",
			siteURL:    "",
		}
		svc := testSvc(t, Config{Domains: unset})
		if _, err := svc.Feed(ctx, "index", "", nil, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unset site.url err = %v, want ErrNotFound", err)
		}

		// site.url host != canonical domain → protocol untrusted (two sources
		// disagree), never guessed.
		mismatch := &fakeDomains{
			rows:       []seo.DomainRow{{Domain: "registered.example", BindType: seo.BindTypeSite}},
			mainDomain: "other.example",
			siteURL:    "https://other.example",
		}
		svc = testSvc(t, Config{Domains: mismatch})
		if _, err := svc.Feed(ctx, "index", "", nil, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("mismatched-host err = %v, want ErrNotFound", err)
		}
	})

	t.Run("cache/read_through_renders_once_then_replays", func(t *testing.T) {
		feeder := &fakeFeeder{rows: map[urlrule.Kind][]FeedRow{urlrule.KindVod: {vodRow()}}}
		cache := newFakeCache()
		svc := testSvc(t, Config{
			Domains:  trustedDomains(),
			Feeder:   feeder,
			Cache:    cache,
			CacheCtx: &fakeCacheCtx{versions: []string{"v1", "v2", "v3", "v4", "v5", "v6"}, hidden: []int64{}},
		})

		first, err := svc.Feed(ctx, "index", "", nil, "main.example")
		if err != nil {
			t.Fatalf("first Feed error = %v", err)
		}
		if feeder.callsCount() != 2 { // vod + art
			t.Fatalf("first Feed feeder calls = %d, want 2", feeder.callsCount())
		}
		if cache.entries() != 1 {
			t.Fatalf("cache entries after first Feed = %d, want 1", cache.entries())
		}

		second, err := svc.Feed(ctx, "index", "", nil, "main.example")
		if err != nil {
			t.Fatalf("second Feed error = %v", err)
		}
		if second != first {
			t.Fatalf("cache replay differs from first render")
		}
		if feeder.callsCount() != 2 {
			t.Fatalf("cache hit still called feeder: calls = %d, want 2", feeder.callsCount())
		}
	})
}
