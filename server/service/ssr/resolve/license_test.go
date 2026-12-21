package resolve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
)

// fixedVersion is a VersionSource returning a fixed value.
type fixedVersion struct {
	v   cachewrite.Version
	err error
}

func (f fixedVersion) Current(context.Context) (cachewrite.Version, error) { return f.v, f.err }

func enabledIssuer(v VersionSource) *LicenseIssuer {
	return NewLicenseIssuer(cachepolicy.New(cachepolicy.Config{Enabled: true}), v, LicenseConfig{
		AllowedKeys: []string{"page"},
		HTMLDir:     "html",
		Now:         func() time.Time { return time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC) },
	})
}

// TestLicenseIssuerGrantsForCacheableMiss asserts a cacheable miss yields a
// licence carrying every key dimension the write side re-checks.
func TestLicenseIssuerGrantsForCacheableMiss(t *testing.T) {
	l := enabledIssuer(fixedVersion{v: 5})
	site := &Site{Domain: "main.example", Published: true, Template: "default", Langs: []string{"zh-Hans"}}
	lic := l.Issue(context.Background(), site, "", "/", Request{
		Method: "GET",
		Host:   "main.example",
		Path:   "/",
		Query:  map[string][]string{"page": {"2"}, "evil": {"x"}},
	}, cachepolicy.PageHome, []string{"home"})
	if lic == nil {
		t.Fatal("Issue() = nil, want a licence")
	}
	if lic.Domain != "main.example" || lic.Lang != "" || lic.Route != "/" {
		t.Fatalf("licence key dims = %q/%q/%q, want main.example// /", lic.Domain, lic.Lang, lic.Route)
	}
	if lic.TemplatePack != "default" || lic.HTMLDir != "html" {
		t.Fatalf("template dims = %q/%q, want default/html", lic.TemplatePack, lic.HTMLDir)
	}
	if lic.Version != 5 {
		t.Fatalf("Version = %d, want 5", lic.Version)
	}
	if lic.PageType != cachepolicy.PageHome {
		t.Fatalf("PageType = %q, want home", lic.PageType)
	}
	if len(lic.Tags) != 1 || lic.Tags[0] != "home" {
		t.Fatalf("Tags = %v, want [home]", lic.Tags)
	}
	// Query is the last-value scalar form; only page survives into the key.
	if got, ok := lic.Query["page"].(string); !ok || got != "2" {
		t.Fatalf("Query[page] = %v, want \"2\"", lic.Query["page"])
	}
	// ExpiresAt is strictly after the fixed now.
	if !lic.ExpiresAt.After(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("ExpiresAt = %v, want after the fixed now", lic.ExpiresAt)
	}
}

// TestLicenseIssuerDeclinesNonCacheable asserts the issuer refuses a licence
// when the cache is disabled, the site has no domain, or no version source is
// configured — all without failing the resolve (nil licence).
func TestLicenseIssuerDeclinesNonCacheable(t *testing.T) {
	cases := []struct {
		name   string
		policy cachepolicy.Policy
		site   *Site
		vers   VersionSource
	}{
		{
			name:   "cache disabled",
			policy: cachepolicy.New(cachepolicy.Config{Enabled: false}),
			site:   publishedSite(),
			vers:   fixedVersion{v: 5},
		},
		{
			name:   "empty domain",
			policy: cachepolicy.New(cachepolicy.Config{Enabled: true}),
			site:   &Site{Domain: "", Published: true},
			vers:   fixedVersion{v: 5},
		},
		{
			name:   "nil site",
			policy: cachepolicy.New(cachepolicy.Config{Enabled: true}),
			site:   nil,
			vers:   fixedVersion{v: 5},
		},
		{
			name:   "no version source",
			policy: cachepolicy.New(cachepolicy.Config{Enabled: true}),
			site:   publishedSite(),
			vers:   nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := NewLicenseIssuer(tc.policy, tc.vers, LicenseConfig{Now: func() time.Time { return time.Now() }})
			if lic := l.Issue(context.Background(), tc.site, "", "/", Request{Method: "GET", Path: "/"}, cachepolicy.PageHome, nil); lic != nil {
				t.Fatalf("Issue() = %+v, want nil licence", lic)
			}
		})
	}
}

// TestLicenseIssuerVersionReadFailureDeclines asserts a version read failure is
// a best-effort no-licence (never an error).
func TestLicenseIssuerVersionReadFailureDeclines(t *testing.T) {
	l := enabledIssuer(fixedVersion{err: errors.New("valkey down")})
	if lic := l.Issue(context.Background(), publishedSite(), "", "/", Request{Method: "GET", Path: "/"}, cachepolicy.PageHome, nil); lic != nil {
		t.Fatalf("Issue() = %+v, want nil on version read failure", lic)
	}
}

// TestResolveAttachesLicenseOnMiss wires the issuer into the Service decision
// order: a real content miss carries the licence, while the synthetic home
// (nil content) and a reject never do.
// TestResolveAttachesLicenseOnMiss verifies a real content miss carries a
// licence, the synthetic home never does, and a NoStore miss (the verification
// wall) never does.
func TestResolveAttachesLicenseOnMiss(t *testing.T) {
	issuer := enabledIssuer(fixedVersion{v: 7})
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindMiss, Page: &Page{Template: "page.html", Title: "real"}, PageType: cachepolicy.PageDetail, Tags: []string{"content:vod:42"}}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content).WithLicenses(issuer)

	resp, err := s.Resolve(context.Background(), Request{Method: "GET", Host: "main.example", Path: "/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.License == nil {
		t.Fatal("real content miss must carry a licence")
	}
	if resp.License.Version != 7 || resp.License.Route != "/vod/42.html" {
		t.Fatalf("licence = %+v, want version 7 route /vod/42.html", resp.License)
	}

	// Synthetic home (no content resolver) never carries a licence.
	synth := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil
	}}, nil).WithLicenses(issuer)
	resp, err = synth.Resolve(context.Background(), Request{Method: "GET", Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve(synthetic): %v", err)
	}
	if resp.License != nil {
		t.Fatalf("synthetic home must not carry a licence, got %+v", resp.License)
	}
}

// TestResolveNoStoreSkipsLicense locks P0-1: a NoStore miss (the verification
// wall page) must never be granted a licence, so the SSR cannot write it to the
// shared page cache.
func TestResolveNoStoreSkipsLicense(t *testing.T) {
	issuer := enabledIssuer(fixedVersion{v: 7})
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindMiss, NoStore: true, Page: &Page{Template: "verify", Title: "验证"}}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content).WithLicenses(issuer)

	resp, err := s.Resolve(context.Background(), Request{Method: "GET", Host: "main.example", Path: "/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page == nil || resp.Page.Template != "verify" {
		t.Fatalf("resp = %+v, want verify miss", resp)
	}
	if resp.License != nil {
		t.Fatalf("verify wall must not carry a licence, got %+v", resp.License)
	}
}

// TestNormalizeV10Query locks issue #1409: v10 `by`→`order` and a v10 `order`
// of asc/desc → `sort`, so the licence cache key matches the canonical.
func TestNormalizeV10Query(t *testing.T) {
	cases := []struct {
		in, want map[string][]string
	}{
		{map[string][]string{"by": {"id"}}, map[string][]string{"order": {"id"}}},
		{map[string][]string{"order": {"asc"}}, map[string][]string{"sort": {"asc"}}},
		{map[string][]string{"order": {"DESC"}}, map[string][]string{"sort": {"desc"}}},
		{map[string][]string{"by": {"hits"}, "order": {"asc"}}, map[string][]string{"order": {"hits"}, "sort": {"asc"}}},
		{map[string][]string{"order": {"id"}}, map[string][]string{"order": {"id"}}},
	}
	for i, c := range cases {
		got := normalizeV10Query(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("case %d: len = %d, want %d (%v)", i, len(got), len(c.want), got)
		}
		for k, wantV := range c.want {
			gv, ok := got[k]
			if !ok || len(gv) != len(wantV) || gv[0] != wantV[0] {
				t.Fatalf("case %d: key %q = %v, want %v", i, k, gv, wantV)
			}
		}
	}
}

// TestLicenseJSONRoundtrip verifies the licence serializes to the wire shape
// the pagecache handler parses (snake_case names, version int).
func TestLicenseJSONRoundtrip(t *testing.T) {
	l := enabledIssuer(fixedVersion{v: 5})
	lic := l.Issue(context.Background(), publishedSite(), "zh-Hans", "/", Request{Method: "GET", Path: "/"}, cachepolicy.PageHome, []string{"home"})
	if lic == nil {
		t.Fatal("Issue() = nil")
	}
	b, err := json.Marshal(lic)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"domain":"main.example"`, `"lang":"zh-Hans"`, `"version":5`, `"page_type":"home"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Fatalf("wire licence %s missing %s", b, want)
		}
	}
}
