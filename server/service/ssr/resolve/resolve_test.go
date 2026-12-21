package resolve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSiteResolver implements SiteResolver with a fixed function.
type fakeSiteResolver struct {
	fn func(ctx context.Context, domain string) (*Site, error)
}

func (f fakeSiteResolver) Resolve(ctx context.Context, domain string) (*Site, error) {
	return f.fn(ctx, domain)
}

// fakeContentResolver implements ContentResolver with a fixed function and a
// call counter so tests can assert the structural gates run before content.
type fakeContentResolver struct {
	calls int
	fn    func(ctx context.Context, site *Site, r Route, req Request) (Result, error)
}

func (f *fakeContentResolver) Resolve(ctx context.Context, site *Site, r Route, req Request) (Result, error) {
	f.calls++
	return f.fn(ctx, site, r, req)
}

func publishedSite() *Site {
	return &Site{Domain: "main.example", Published: true, Langs: []string{"zh-Hans"}}
}

// TestD05 is the D05 domain entry for the internal page resolve endpoint
// (F00 内部页面最小链路). It exercises the four verdicts and the synthetic-home
// fallback against the real Service decision order; the providers are fakes so
// the decision logic is tested without a database or HTTP server.
func TestD05(t *testing.T) {
	t.Run("empty_db_synthetic_home", testEmptyDBSyntheticHome)
	t.Run("synthetic_home_fields_independent_of_db", testSyntheticHomeFieldsIndependentOfDB)
	t.Run("synthetic_page_number_from_query", testSyntheticPageNumberFromQuery)
	t.Run("redirect_bare_detail_to_canonical", testRedirectBareDetail)
	t.Run("hit_replayed", testHitReplayed)
	t.Run("miss_with_page_model", testMissWithPageModel)
	t.Run("reject_unpublished_site", testRejectUnpublishedSite)
	t.Run("reject_disabled_language", testRejectDisabledLanguage)
	t.Run("reject_unknown_route", testRejectUnknownRoute)
	t.Run("reject_non_get_method", testRejectNonGetMethod)
	t.Run("reject_detail_without_data", testRejectDetailWithoutData)
	t.Run("host_normalized_before_site_lookup", testHostNormalizedBeforeSiteLookup)
	t.Run("nil_providers_degrade_to_synthetic_home", testNilProvidersDegradeToSyntheticHome)
	t.Run("custom_route_hook_reverse_resolves", testCustomRouteHook)
	t.Run("http_endpoint_real_roundtrip", testHTTPEndpointRoundtrip)
	t.Run("http_endpoint_provider_error_controlled_502", testHTTPEndpointProviderError)
}

// testEmptyDBSyntheticHome verifies the F00 minimal-link contract: with no
// site configured (empty database) the home route returns a miss carrying a
// synthetic home page, not an error.
func testEmptyDBSyntheticHome(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil // empty database
	}}, nil)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss {
		t.Fatalf("kind = %q, want %q", resp.Kind, KindMiss)
	}
	if resp.Page == nil {
		t.Fatal("expected a synthetic page on empty database")
	}
	if resp.Page.Template != "page.html" {
		t.Errorf("template = %q, want page.html", resp.Page.Template)
	}
	if resp.Page.Title != syntheticTitle {
		t.Errorf("title = %q, want %q", resp.Page.Title, syntheticTitle)
	}
}

// testSyntheticHomeFieldsIndependentOfDB verifies the synthetic home's first
// screen carries a title, a body summary and reachable links, none of which
// require a database.
func testSyntheticHomeFieldsIndependentOfDB(t *testing.T) {
	p := SyntheticHome("/", 1)

	if strings.TrimSpace(p.Title) == "" {
		t.Error("title must be non-empty")
	}
	if strings.TrimSpace(p.Description) == "" {
		t.Error("description (body summary) must be non-empty")
	}
	if len(p.Data.Items) == 0 {
		t.Fatal("synthetic home must expose reachable links")
	}
	for i, it := range p.Data.Items {
		if strings.TrimSpace(it.Title) == "" {
			t.Errorf("item %d title empty", i)
		}
		if !strings.HasPrefix(it.URL, "/") {
			t.Errorf("item %d URL = %q, want a site-relative route link", i, it.URL)
		}
	}
	// Page 1 has no previous page, and there is no next page in an empty DB.
	if p.Data.Prev != "" || p.Data.Next != "" {
		t.Errorf("page 1 of an empty DB must have no pager links, got prev=%q next=%q", p.Data.Prev, p.Data.Next)
	}
}

// testSyntheticPageNumberFromQuery verifies the page number (and its pager)
// derives from the request query, not from any database count.
func testSyntheticPageNumberFromQuery(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil
	}}, nil)

	resp, err := s.Resolve(context.Background(), Request{
		Method: http.MethodGet,
		Host:   "main.example",
		Path:   "/",
		Query:  map[string][]string{"page": {"3"}},
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page == nil {
		t.Fatalf("want miss + synthetic page, got kind=%q page=%v", resp.Kind, resp.Page)
	}
	// page 3 -> previous page link is page 2 (PagedCanonical adds ?page=2).
	if resp.Page.Data.Prev != "/?page=2" {
		t.Errorf("prev = %q, want %q (page number from query, not DB)", resp.Page.Data.Prev, "/?page=2")
	}

	// An invalid page value clamps to 1 and therefore has no prev link.
	resp, err = s.Resolve(context.Background(), Request{
		Method: http.MethodGet,
		Host:   "main.example",
		Path:   "/",
		Query:  map[string][]string{"page": {"not-a-number"}},
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Page.Data.Prev != "" {
		t.Errorf("invalid page must clamp to 1 (no prev), got prev=%q", resp.Page.Data.Prev)
	}
}

// testRedirectBareDetail verifies the route gate redirects a bare detail path
// to its canonical .html form before any content is read.
func testRedirectBareDetail(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		t.Fatal("content resolver must not be called for a redirect")
		return Result{}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/vod/42"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindRedirect {
		t.Fatalf("kind = %q, want %q", resp.Kind, KindRedirect)
	}
	if resp.Status != http.StatusMovedPermanently {
		t.Errorf("status = %d, want 301", resp.Status)
	}
	if resp.Location != "/vod/42.html" {
		t.Errorf("location = %q, want /vod/42.html", resp.Location)
	}
	if content.calls != 0 {
		t.Errorf("content resolver called %d times, want 0", content.calls)
	}
}

// testHitReplayed verifies a cache hit is passed through as a hit verdict with
// its body and content type preserved.
func testHitReplayed(t *testing.T) {
	body := []byte("<!DOCTYPE html><html><body>cached</body></html>")
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindHit, Body: body, ContentType: "text/html; charset=utf-8"}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindHit {
		t.Fatalf("kind = %q, want %q", resp.Kind, KindHit)
	}
	if string(resp.Body) != string(body) {
		t.Errorf("body not preserved: %q", resp.Body)
	}
	if resp.Status != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.Status)
	}
}

// testMissWithPageModel verifies a miss with business data is returned as-is.
func testMissWithPageModel(t *testing.T) {
	page := &Page{Template: "page.html", Title: "影片详情", Data: PageData{Items: []PageItem{{Title: "第 1 集", URL: "/play/42-1.html"}}}}
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindMiss, Page: page}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page != page {
		t.Fatalf("want miss with the same page model, got kind=%q page=%v", resp.Kind, resp.Page)
	}
}

// testRejectUnpublishedSite verifies the publish gate: a configured but
// unpublished site is rejected 404 and never reaches content resolution.
func testRejectUnpublishedSite(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		t.Fatal("content resolver must not be called for an unpublished site")
		return Result{}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return &Site{Domain: "main.example", Published: false}, nil
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindReject || resp.Status != http.StatusNotFound {
		t.Fatalf("want reject 404, got kind=%q status=%d", resp.Kind, resp.Status)
	}
	if content.calls != 0 {
		t.Errorf("content resolver called %d times, want 0", content.calls)
	}
}

// testRejectDisabledLanguage verifies a language prefix that is not enabled
// routes to 404 (the route does not exist for that language), not a fallback.
func testRejectDisabledLanguage(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		t.Fatal("content resolver must not be called for a disabled language")
		return Result{}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil // only zh-Hans enabled
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/en/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindReject || resp.Status != http.StatusNotFound {
		t.Fatalf("want reject 404, got kind=%q status=%d", resp.Kind, resp.Status)
	}
}

// testRejectUnknownRoute verifies an unmatched path 404s instead of resolving
// to a synthetic page or a fallback controller.
func testRejectUnknownRoute(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, nil)

	for _, path := range []string{"/nonexistent", "/vod", "/vod/42/extra", "/vod/42/", "/unknown/thing"} {
		resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: path})
		if err != nil {
			t.Fatalf("Resolve(%q): %v", path, err)
		}
		if resp.Kind != KindReject || resp.Status != http.StatusNotFound {
			t.Errorf("path %q: want reject 404, got kind=%q status=%d", path, resp.Kind, resp.Status)
		}
	}
}

// testRejectNonGetMethod verifies the method gate rejects non-page methods.
func testRejectNonGetMethod(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, nil)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodPost, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindReject || resp.Status != http.StatusMethodNotAllowed {
		t.Fatalf("want reject 405, got kind=%q status=%d", resp.Kind, resp.Status)
	}
}

// testRejectDetailWithoutData verifies a non-home route with no business data
// 404s instead of serving a fabricated page; only the home route synthesizes.
func testRejectDetailWithoutData(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindMiss, Page: nil}, nil // no business data
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/vod/42.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindReject || resp.Status != http.StatusNotFound {
		t.Fatalf("want reject 404 for a detail with no data, got kind=%q status=%d", resp.Kind, resp.Status)
	}
}

// testHostNormalizedBeforeSiteLookup verifies the raw Host is normalized
// (case, port) exactly once before the site resolver is consulted, so a
// poisoned Host cannot influence the lookup key.
func testHostNormalizedBeforeSiteLookup(t *testing.T) {
	var seen string
	s := New(fakeSiteResolver{fn: func(_ context.Context, domain string) (*Site, error) {
		seen = domain
		return publishedSite(), nil
	}}, nil)

	_, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "MAIN.EXAMPLE.COM:8080", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if seen != "main.example.com" {
		t.Errorf("site resolver received %q, want normalized main.example.com", seen)
	}

	// An illegal host normalizes to "" and still resolves (fallback, never a
	// 5xx or a rejection on its own).
	_, err = s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "bad_host!", Path: "/"})
	if err != nil {
		t.Fatalf("illegal host must fall back, got error: %v", err)
	}
}

// testNilProvidersDegradeToSyntheticHome verifies nil providers are safe: a
// nil site resolver (empty DB) and nil content resolver (no data) still yield
// the synthetic home on the home route without panicking.
func testNilProvidersDegradeToSyntheticHome(t *testing.T) {
	s := New(nil, nil)
	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page == nil || resp.Page.Title != syntheticTitle {
		t.Fatalf("nil providers must yield the synthetic home, got kind=%q page=%v", resp.Kind, resp.Page)
	}
}

// testCustomRouteHook locks P1-3: a path unknown to matchRoute (a custom
// url_rule.actor template) is reverse-resolved by the custom-route hook and
// reaches the content resolver instead of 404ing.
func testCustomRouteHook(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, r Route, _ Request) (Result, error) {
		if r.Kind != "actor" || r.ID != "1" {
			t.Fatalf("content resolver route = %+v, want actor/1", r)
		}
		return Result{Kind: KindMiss, Page: &Page{Template: "page.html"}}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content).WithCustomRoute(func(_ context.Context, path string) (Route, bool, error) {
		if path == "/star/1.html" {
			return Route{Kind: "actor", ID: "1"}, true, nil
		}
		return Route{}, false, nil
	})

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/star/1.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page == nil {
		t.Fatalf("custom route -> (%+v), want miss", resp)
	}
}

// testHTTPEndpointRoundtrip drives the real HTTP endpoint (POST
// /internal/v1/pages/resolve) over a loopback listener with the same JSON
// contract the SSR pageapi client sends. On an empty database it must return
// 200 and a miss carrying the synthetic home page whose first screen has a
// title, summary, reachable links.
func testHTTPEndpointRoundtrip(t *testing.T) {
	srv := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil // empty database
	}}, nil)
	ts := httptest.NewServer(NewHTTPHandler(srv))
	defer ts.Close()

	payload, err := json.Marshal(Request{
		Method: http.MethodGet,
		Host:   "main.example",
		Path:   "/",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	resp, err := http.Post(ts.URL+InternalResolvePath, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST resolve: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out Response
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Kind != KindMiss || out.Page == nil {
		t.Fatalf("want miss + synthetic page, got kind=%q page=%v", out.Kind, out.Page)
	}
	if strings.TrimSpace(out.Page.Title) == "" || strings.TrimSpace(out.Page.Description) == "" {
		t.Fatalf("synthetic first screen incomplete: title=%q description=%q", out.Page.Title, out.Page.Description)
	}
	if len(out.Page.Data.Items) == 0 {
		t.Fatalf("synthetic first screen has no reachable links")
	}

	// The endpoint itself is POST-only.
	res, err := http.Get(ts.URL + InternalResolvePath)
	if err != nil {
		t.Fatalf("GET resolve: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", res.StatusCode)
	}

	// Malformed JSON is a 400 validation rejection, never a panic/500.
	res, err = http.Post(ts.URL+InternalResolvePath, "application/json", strings.NewReader("{"))
	if err != nil {
		t.Fatalf("POST malformed: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed status = %d, want 400", res.StatusCode)
	}
}

// testHTTPEndpointProviderError verifies a provider failure becomes a
// controlled 502 without leaking the provider's error text (the SSR maps this
// non-2xx to its own controlled 502 page).
func testHTTPEndpointProviderError(t *testing.T) {
	srv := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, errors.New("secret db host leaked")
	}}, nil)
	ts := httptest.NewServer(NewHTTPHandler(srv))
	defer ts.Close()

	payload, _ := json.Marshal(Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	resp, err := http.Post(ts.URL+InternalResolvePath, "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST resolve: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	if strings.Contains(body.String(), "secret db host leaked") {
		t.Fatalf("provider error leaked in body: %s", body.String())
	}
}
