package robots

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// stubBase is a synthetic BaseURLProvider; no database, cache, config store or
// network is touched.
type stubBase struct {
	url string
	err error
}

func (s stubBase) PublicBaseURL(context.Context) (string, error) {
	return s.url, s.err
}

const fixedLines = "User-agent: *\nAllow: /\nDisallow: /admin/\nDisallow: /api/\n"

// TestRenderSiteDomain mirrors RobotsPerDomainTest: a site-bound domain keeps
// Allow: / plus a Sitemap: line pointing at its own index key.
func TestRenderSiteDomain(t *testing.T) {
	svc := New(stubBase{url: "https://static.example"})

	got, err := svc.Render(context.Background(), DomainContext{
		Domain:   "main.example",
		BindType: BindTypeSite,
		Matched:  true,
	})
	if err != nil {
		t.Fatalf("Render(site) err = %v, want nil", err)
	}

	want := fixedLines + "\nSitemap: https://static.example/sitemaps/main.example/sitemap-index.xml\n"
	if got != want {
		t.Fatalf("Render(site) =\n%q\nwant\n%q", got, want)
	}
}

// TestRenderMobileDomain asserts the core D05 difference: the mobile domain
// stays crawlable (Allow: /) but never carries a Sitemap: line.
func TestRenderMobileDomain(t *testing.T) {
	svc := New(stubBase{url: "https://static.example"})

	got, err := svc.Render(context.Background(), DomainContext{
		Domain:   "m.example.com",
		BindType: BindTypeMobile,
		IsMobile: true,
		Matched:  true,
	})
	if err != nil {
		t.Fatalf("Render(mobile) err = %v, want nil", err)
	}

	if got != fixedLines {
		t.Fatalf("Render(mobile) =\n%q\nwant exactly the four fixed lines\n%q", got, fixedLines)
	}
	if strings.Contains(got, "Sitemap:") {
		t.Fatalf("mobile robots must not contain a Sitemap: line, got %q", got)
	}
}

// TestRenderTypeDomain verifies non-mobile bind types other than site also
// get their own sitemap index and never leak another domain's address.
func TestRenderTypeDomain(t *testing.T) {
	svc := New(stubBase{url: "https://static.example"})

	got, err := svc.Render(context.Background(), DomainContext{
		Domain:   "type.example",
		BindType: BindTypeType,
		BindID:   int64Ptr(1),
		Matched:  true,
	})
	if err != nil {
		t.Fatalf("Render(type) err = %v, want nil", err)
	}

	if !strings.Contains(got, "Sitemap: https://static.example/sitemaps/type.example/sitemap-index.xml") {
		t.Fatalf("Render(type) = %q, want its own sitemap index", got)
	}
	if strings.Contains(got, "main.example") || strings.Contains(got, "m.example.com") {
		t.Fatalf("Render(type) = %q, must not leak other domains", got)
	}
}

// TestRenderNoSitemapWhenBaseUnconfigured: an empty base URL (or nil
// provider) degrades to the four fixed lines, exactly like PHP returning null
// from SitemapObjectKeys::publicBaseUrl().
func TestRenderNoSitemapWhenBaseUnconfigured(t *testing.T) {
	t.Run("empty base url", func(t *testing.T) {
		svc := New(stubBase{url: ""})
		got, err := svc.Render(context.Background(), DomainContext{Domain: "main.example", BindType: BindTypeSite})
		if err != nil {
			t.Fatalf("Render(empty base) err = %v, want nil", err)
		}
		if got != fixedLines {
			t.Fatalf("Render(empty base) =\n%q\nwant\n%q", got, fixedLines)
		}
	})

	t.Run("nil provider", func(t *testing.T) {
		svc := New(nil)
		got, err := svc.Render(context.Background(), DomainContext{Domain: "main.example", BindType: BindTypeSite})
		if err != nil {
			t.Fatalf("Render(nil provider) err = %v, want nil", err)
		}
		if got != fixedLines {
			t.Fatalf("Render(nil provider) =\n%q\nwant\n%q", got, fixedLines)
		}
	})
}

// TestRenderNoSitemapWhenDomainEmpty: a non-mobile context with an empty
// domain cannot form a sitemap index and the provider must not be consulted.
func TestRenderNoSitemapWhenDomainEmpty(t *testing.T) {
	calls := 0
	svc := New(providerFunc(func(context.Context) (string, error) {
		calls++
		return "https://static.example", nil
	}))

	got, err := svc.Render(context.Background(), DomainContext{Domain: "", BindType: BindTypeSite})
	if err != nil {
		t.Fatalf("Render(empty domain) err = %v, want nil", err)
	}
	if got != fixedLines {
		t.Fatalf("Render(empty domain) =\n%q\nwant\n%q", got, fixedLines)
	}
	if calls != 0 {
		t.Fatalf("base URL provider called %d times for empty domain, want 0", calls)
	}
}

// TestRenderMobileSkipsProvider: the mobile branch never asks for the base
// URL, so a broken provider cannot fail a mobile-domain render.
func TestRenderMobileSkipsProvider(t *testing.T) {
	calls := 0
	svc := New(providerFunc(func(context.Context) (string, error) {
		calls++
		return "", errors.New("config store down")
	}))

	got, err := svc.Render(context.Background(), DomainContext{Domain: "m.example.com", BindType: BindTypeMobile, IsMobile: true})
	if err != nil {
		t.Fatalf("Render(mobile) err = %v, want nil", err)
	}
	if got != fixedLines {
		t.Fatalf("Render(mobile) =\n%q\nwant\n%q", got, fixedLines)
	}
	if calls != 0 {
		t.Fatalf("base URL provider called %d times for mobile domain, want 0", calls)
	}
}

// TestRenderProviderErrorSurfaces: a failed base URL lookup is returned to the
// caller instead of silently producing a robots.txt without its Sitemap line.
func TestRenderProviderErrorSurfaces(t *testing.T) {
	svc := New(stubBase{err: errors.New("config store down")})

	_, err := svc.Render(context.Background(), DomainContext{Domain: "main.example", BindType: BindTypeSite})
	if err == nil {
		t.Fatal("Render(provider error) err = nil, want non-nil")
	}
}

// TestRenderCrossDomainIsolation: the main and mobile bodies share the fixed
// lines but differ, and neither leaks the other's domain.
func TestRenderCrossDomainIsolation(t *testing.T) {
	svc := New(stubBase{url: "https://static.example"})

	site, err := svc.Render(context.Background(), DomainContext{Domain: "main.example", BindType: BindTypeSite, Matched: true})
	if err != nil {
		t.Fatalf("Render(site) err = %v", err)
	}
	mobile, err := svc.Render(context.Background(), DomainContext{Domain: "m.example.com", BindType: BindTypeMobile, IsMobile: true, Matched: true})
	if err != nil {
		t.Fatalf("Render(mobile) err = %v", err)
	}

	if site == mobile {
		t.Fatal("site and mobile robots bodies must differ")
	}
	if !strings.Contains(site, "Allow: /") || !strings.Contains(mobile, "Allow: /") {
		t.Fatal("both domains must allow crawling (Allow: /)")
	}
	if !strings.Contains(site, "Disallow: /admin/") {
		t.Fatalf("site robots = %q, want Disallow: /admin/", site)
	}
	if strings.Contains(mobile, "Sitemap:") {
		t.Fatalf("mobile robots = %q, must not contain Sitemap:", mobile)
	}
	if strings.Contains(site, "m.example.com") {
		t.Fatalf("site robots = %q, must not leak mobile domain", site)
	}
	if strings.Contains(mobile, "main.example") {
		t.Fatalf("mobile robots = %q, must not leak main domain", mobile)
	}
}

// providerFunc adapts a function to BaseURLProvider.
type providerFunc func(context.Context) (string, error)

func (f providerFunc) PublicBaseURL(ctx context.Context) (string, error) { return f(ctx) }

func int64Ptr(v int64) *int64 { return &v }
