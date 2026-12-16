package cachegate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/map"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// Compile-time assertions: the production adapters satisfy the gate's narrow
// boundaries, so the integrator can wire *cachestore.Service as both the
// Reader and the TagInvalidator, and *cachewrite.Service as the Writer.
var (
	_ Reader         = (*cachestore.Service)(nil)
	_ TagInvalidator = (*cachestore.Service)(nil)
	_ Writer         = (*cachewrite.Service)(nil)

	errCacheBoom  = errors.New("cache boom")
	errRenderBoom = errors.New("render boom")
)

func enabledPolicy() cachepolicy.Policy {
	return cachepolicy.New(cachepolicy.Config{Enabled: true})
}

func defaultLicense() cachewrite.License {
	return cachewrite.License{
		Domain:       "example.com",
		Lang:         "zh-Hans",
		Route:        "/vod/42",
		Query:        map[string]any{"page": "2"},
		AllowedKeys:  []string{"page"},
		TemplatePack: "default",
		Req:          cachepolicy.Request{},
		PageType:     cachepolicy.PageDetail,
		Version:      5,
		ExpiresAt:    time.Now().Add(time.Hour),
	}
}

func defaultRequest() Request {
	return Request{License: defaultLicense()}
}

func boolPtr(b bool) *bool { return &b }

func renderHTML(body string) RenderFn {
	return func(context.Context) (RenderResult, error) {
		return RenderResult{Body: []byte(body), ContentType: "text/html; charset=utf-8", Status: StatusOK, Cacheable: boolPtr(true)}, nil
	}
}

// encodeCachedValue mirrors cachewrite's {body, response_type} value shape so
// the shared test store round-trips exactly what the write side would persist.
func encodeCachedValue(body []byte, contentType string) string {
	rt := "html"
	if strings.Contains(strings.ToLower(contentType), "json") {
		rt = "json"
	}
	b, _ := json.Marshal(map[string]string{"body": string(body), "response_type": rt})
	return string(b)
}

// fakeReader is the read boundary over a shared in-memory store.
type fakeReader struct {
	store   map[string]string
	err     error
	gets    int
	lastKey string
}

func (r *fakeReader) Get(_ context.Context, key string) (string, bool, error) {
	r.gets++
	r.lastKey = key
	if r.err != nil {
		return "", false, r.err
	}
	v, ok := r.store[key]
	return v, ok, nil
}

// fakeWriter is the write boundary over the same in-memory store. It derives
// the key from the licence exactly like cachewrite does, persists the
// {body, response_type} value, and records the request for assertions.
type fakeWriter struct {
	store   map[string]string
	err     error
	writes  int
	last    *cachewrite.Request
	lastKey string
}

func (w *fakeWriter) Write(_ context.Context, req cachewrite.Request) cachewrite.Outcome {
	w.writes++
	cp := req
	w.last = &cp
	key, err := pagekey.KeyFromDomain(
		req.License.Domain, req.License.Lang, req.License.Route, req.License.Query, req.License.AllowedKeys,
		req.License.Req.Authenticated, pagekey.TemplateKeyComponent(req.License.TemplatePack, req.License.HTMLDir, req.License.AdsVariant),
	)
	if err != nil {
		return cachewrite.Outcome{Body: req.Body, ContentType: req.ContentType, Reason: cachewrite.ReasonInvalidDomain}
	}
	w.lastKey = key
	if w.err != nil {
		return cachewrite.Outcome{Body: req.Body, ContentType: req.ContentType, Reason: cachewrite.ReasonStoreFailure}
	}
	if w.store != nil {
		w.store[key] = encodeCachedValue(req.Body, req.ContentType)
	}
	return cachewrite.Outcome{Body: req.Body, ContentType: req.ContentType, Written: true, Reason: cachewrite.ReasonWritten}
}

// fakeTagInvalidator records the tags it was asked to invalidate and the
// per-tag delete counts, so the Invalidator's tag-name mapping is observable.
type fakeTagInvalidator struct {
	deleted map[string]int
	err     error
	calls   []string
}

func (f *fakeTagInvalidator) InvalidateTag(_ context.Context, tag string) (int, error) {
	f.calls = append(f.calls, tag)
	if f.err != nil {
		return 0, f.err
	}
	if f.deleted == nil {
		return 0, nil
	}
	return f.deleted[tag], nil
}

// TestD05 is the domain-05 acceptance entry for the page-cache gate and
// invalidator slice. G03 is the cache-hit read-through vector (cache.md §7
// vector 1: the second hit does not query the database); G07 is the fault and
// bypass vector (fragment/random-order/missing-domain requests never read or
// write, and a read failure degrades to a fresh render).
func TestD05(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("miss_renders_writes_then_hit_replays_without_requery", TestRememberMissRendersWritesThenHitReplays)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("missing_domain_context_bypasses", TestRememberMissingDomainBypasses)
		t.Run("random_order_bypasses", TestRememberRandomOrderBypasses)
		t.Run("ajax_fragment_bypasses", TestRememberAjaxFragmentBypasses)
		t.Run("htmx_fragment_bypasses", TestRememberHtmxFragmentBypasses)
		t.Run("read_failure_degrades_to_render", TestRememberReadFailureDegradesToRender)
		t.Run("write_failure_still_returns_response", TestRememberWriteFailureStillReturnsResponse)
	})
}

// TestRememberMissRendersWritesThenHitReplays is the G03 positive: a miss
// renders once and writes back, the second identical request is a hit that
// replays the stored bytes without calling the render closure again (命中二次
// 不查库 — the whole query chain lives inside the closure).
func TestRememberMissRendersWritesThenHitReplays(t *testing.T) {
	store := map[string]string{}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: store}, Writer: &fakeWriter{store: store}})

	queries := 0
	render := func(context.Context) (RenderResult, error) {
		queries++
		return RenderResult{Body: []byte("<html>fresh</html>"), ContentType: "text/html; charset=utf-8", Status: StatusOK, Cacheable: boolPtr(true)}, nil
	}

	first, err := gate.Remember(context.Background(), defaultRequest(), render)
	if err != nil {
		t.Fatalf("first Remember: %v", err)
	}
	if first.Replayed {
		t.Fatal("first request must be a miss, not a replay")
	}
	if !first.Written || first.Reason != cachewrite.ReasonWritten {
		t.Fatalf("first = written=%t reason=%q, want written=true reason=written", first.Written, first.Reason)
	}
	if string(first.Body) != "<html>fresh</html>" {
		t.Fatalf("first body = %q", first.Body)
	}
	if queries != 1 {
		t.Fatalf("queries after first = %d, want 1", queries)
	}

	second, err := gate.Remember(context.Background(), defaultRequest(), render)
	if err != nil {
		t.Fatalf("second Remember: %v", err)
	}
	if !second.Replayed {
		t.Fatal("second request must be a cache hit")
	}
	if second.Written {
		t.Fatal("a cache hit must not write again")
	}
	if string(second.Body) != "<html>fresh</html>" {
		t.Fatalf("replayed body = %q, want the stored bytes verbatim", second.Body)
	}
	if queries != 1 {
		t.Fatalf("cache hit must not re-query: queries = %d, want 1", queries)
	}
}

// TestRememberHitReplaysWithoutRendering asserts a hit replays the stored body
// and content type without calling the render closure at all.
func TestRememberHitReplaysWithoutRendering(t *testing.T) {
	store := map[string]string{}
	key, err := pagekey.KeyFromDomain("example.com", "zh-Hans", "/vod/42", map[string]any{"page": "2"}, []string{"page"}, false, "default")
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	store[key] = encodeCachedValue([]byte("<html>cached</html>"), "text/html; charset=utf-8")

	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: store}, Writer: &fakeWriter{store: store}})
	called := false
	res, err := gate.Remember(context.Background(), defaultRequest(), func(context.Context) (RenderResult, error) {
		called = true
		return renderHTML("<html>fresh</html>")(context.Background())
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if called {
		t.Fatal("hit must not call the render closure")
	}
	if !res.Replayed || string(res.Body) != "<html>cached</html>" {
		t.Fatalf("hit = replayed=%t body=%q, want replayed=true body=cached", res.Replayed, res.Body)
	}
	if res.ContentType != "text/html; charset=utf-8" {
		t.Fatalf("replayed content type = %q", res.ContentType)
	}
}

// TestRememberReplayContentTypeJSON asserts a json response_type replays as
// application/json (the stored bytes are replayed verbatim, never re-encoded).
func TestRememberReplayContentTypeJSON(t *testing.T) {
	store := map[string]string{}
	key, _ := pagekey.KeyFromDomain("example.com", "zh-Hans", "/vod/42", map[string]any{"page": "2"}, []string{"page"}, false, "default")
	store[key] = encodeCachedValue([]byte(`{"ok":true}`), "application/json; charset=utf-8")

	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: store}, Writer: &fakeWriter{store: store}})
	res, err := gate.Remember(context.Background(), defaultRequest(), renderHTML("unused"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if !res.Replayed || res.ContentType != "application/json; charset=utf-8" || string(res.Body) != `{"ok":true}` {
		t.Fatalf("json hit = replayed=%t type=%q body=%q", res.Replayed, res.ContentType, res.Body)
	}
}

// TestRememberCorruptPayloadRerenders asserts a corrupt/unparseable cached
// value is treated as a miss (re-render), not a silent empty replay.
func TestRememberCorruptPayloadRerenders(t *testing.T) {
	store := map[string]string{}
	key, _ := pagekey.KeyFromDomain("example.com", "zh-Hans", "/vod/42", map[string]any{"page": "2"}, []string{"page"}, false, "default")
	store[key] = "not-json"

	reader := &fakeReader{store: store}
	writer := &fakeWriter{store: store}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})
	res, err := gate.Remember(context.Background(), defaultRequest(), renderHTML("<html>fresh</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || string(res.Body) != "<html>fresh</html>" {
		t.Fatalf("corrupt payload = replayed=%t body=%q, want a fresh render", res.Replayed, res.Body)
	}
	if writer.writes != 1 {
		t.Fatalf("corrupt payload must fall through to write, writes=%d", writer.writes)
	}
}

// TestRememberKeyExcludesNonWhitelistedQuery asserts the derived key drops
// non-whitelisted query parameters (cache.md §3 key anti-poisoning).
func TestRememberKeyExcludesNonWhitelistedQuery(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	req := defaultRequest()
	req.License.Query = map[string]any{"page": "2", "evil": "injected", "utm_campaign": "junk"}
	if _, err := gate.Remember(context.Background(), req, renderHTML("<html>x</html>")); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if writer.lastKey == "" {
		t.Fatal("writer did not record a key")
	}
	for _, banned := range []string{"evil", "utm_campaign"} {
		if strings.Contains(writer.lastKey, banned) {
			t.Fatalf("derived key %q leaked non-whitelisted parameter %q", writer.lastKey, banned)
		}
	}
}

// TestRememberAppendsDomainTag asserts every successful write carries the
// whole-domain tag (PageCacheInvalidator::domainTag), so a template switch /
// online edit can clear the domain with one invalidation.
func TestRememberAppendsDomainTag(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	req := defaultRequest()
	req.License.Tags = []string{"content:vod:42"}
	if _, err := gate.Remember(context.Background(), req, renderHTML("<html>x</html>")); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if writer.last == nil {
		t.Fatal("writer did not record a request")
	}
	found := false
	for _, tag := range writer.last.License.Tags {
		if tag == "domain:example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("write tags = %v, want the domain tag domain:example.com appended", writer.last.License.Tags)
	}
}

// --- Bypass negatives (render-only, no read, no write) ---

func TestRememberMissingDomainBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.License.Domain = ""
	res, err := gate.Remember(context.Background(), req, renderHTML("<html>rendered</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || res.Written {
		t.Fatalf("missing domain = replayed=%t written=%t, want neither", res.Replayed, res.Written)
	}
	if string(res.Body) != "<html>rendered</html>" {
		t.Fatalf("missing domain must still render, body = %q", res.Body)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("missing domain must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

func TestRememberRandomOrderBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.License.AllowedKeys = []string{"order", "page"}
	req.License.Query = map[string]any{"order": "rnd", "page": "1"}
	res, err := gate.Remember(context.Background(), req, renderHTML("<html>random</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || res.Written {
		t.Fatalf("random order = replayed=%t written=%t, want neither", res.Replayed, res.Written)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("random order must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

// TestRememberOrderNotAllowedKeyCaches asserts that order=rnd only bypasses
// when "order" is a cache-significant key (v11 in_array('order',
// $allowedQueryKeys)); otherwise the request is cached normally.
func TestRememberOrderNotAllowedKeyCaches(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest() // AllowedKeys = ["page"], order not whitelisted
	req.License.Query = map[string]any{"order": "rnd", "page": "1"}
	res, err := gate.Remember(context.Background(), req, renderHTML("<html>cached</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || !res.Written {
		t.Fatalf("non-significant order=rnd = replayed=%t written=%t, want written=true", res.Replayed, res.Written)
	}
}

func TestRememberAjaxFragmentBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.AjaxTemplate = true
	res, err := gate.Remember(context.Background(), req, renderHTML("<div>fragment</div>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || res.Written {
		t.Fatalf("ajax fragment = replayed=%t written=%t, want neither", res.Replayed, res.Written)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("ajax fragment must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

func TestRememberHtmxFragmentBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.HtmxRequest = true
	res, err := gate.Remember(context.Background(), req, renderHTML("<div>fragment</div>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Replayed || res.Written {
		t.Fatalf("htmx fragment = replayed=%t written=%t, want neither", res.Replayed, res.Written)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("htmx fragment must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

func TestRememberPreviewBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.License.Req.ThemeDesignPreview = true
	if _, err := gate.Remember(context.Background(), req, renderHTML("<html>preview</html>")); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("preview must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

func TestRememberPopedomFilterBypasses(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	req := defaultRequest()
	req.License.Req.Authenticated = true
	req.License.Req.PopedomFilter = true
	if _, err := gate.Remember(context.Background(), req, renderHTML("<html>filtered</html>")); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if reader.gets != 0 || writer.writes != 0 {
		t.Fatalf("popedom filter must not touch the cache: reads=%d writes=%d", reader.gets, writer.writes)
	}
}

// --- Shared / write eligibility (render but no write) ---

func TestRememberAuthenticatedNotSharedRendersNoWrite(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	req := defaultRequest()
	req.License.Req.Authenticated = true // disable_for_authenticated defaults true → shared=false
	res, err := gate.Remember(context.Background(), req, renderHTML("<html>personal</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Written {
		t.Fatal("authenticated request must not write to the shared cache")
	}
	if string(res.Body) != "<html>personal</html>" {
		t.Fatalf("authenticated request must still render, body = %q", res.Body)
	}
	if writer.writes != 0 {
		t.Fatalf("authenticated request must not write: writes=%d", writer.writes)
	}
}

func TestRememberNon200NotWritten(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	res, err := gate.Remember(context.Background(), defaultRequest(), func(context.Context) (RenderResult, error) {
		return RenderResult{Body: []byte("not found"), ContentType: "text/html; charset=utf-8", Status: 404, Cacheable: boolPtr(true)}, nil
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Written || writer.writes != 0 {
		t.Fatalf("non-200 must not write: written=%t writes=%d", res.Written, writer.writes)
	}
}

func TestRememberNonCacheableNotWritten(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	res, err := gate.Remember(context.Background(), defaultRequest(), func(context.Context) (RenderResult, error) {
		return RenderResult{Body: []byte("<html>locked</html>"), ContentType: "text/html; charset=utf-8", Status: StatusOK, Cacheable: boolPtr(false)}, nil
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Written || writer.writes != 0 {
		t.Fatalf("cacheable=false must not write: written=%t writes=%d", res.Written, writer.writes)
	}
	if string(res.Body) != "<html>locked</html>" {
		t.Fatalf("non-cacheable must still render, body = %q", res.Body)
	}
}

// --- Faults (degrade to a fresh render, never a 5xx) ---

func TestRememberReadFailureDegradesToRender(t *testing.T) {
	reader := &fakeReader{store: map[string]string{}, err: errCacheBoom}
	writer := &fakeWriter{store: map[string]string{}}
	gate := New(Config{Policy: enabledPolicy(), Reader: reader, Writer: writer})

	res, err := gate.Remember(context.Background(), defaultRequest(), renderHTML("<html>fresh</html>"))
	if err != nil {
		t.Fatalf("read failure must degrade to a render, got err %v", err)
	}
	if res.Replayed {
		t.Fatal("read failure must not report a replay")
	}
	if string(res.Body) != "<html>fresh</html>" {
		t.Fatalf("read failure must render, body = %q", res.Body)
	}
	if !res.Written {
		t.Fatal("a degraded miss must still write back (the render succeeded)")
	}
}

func TestRememberWriteFailureStillReturnsResponse(t *testing.T) {
	writer := &fakeWriter{store: map[string]string{}, err: errCacheBoom}
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: writer})

	res, err := gate.Remember(context.Background(), defaultRequest(), renderHTML("<html>fresh</html>"))
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if res.Written || res.Reason != cachewrite.ReasonStoreFailure {
		t.Fatalf("write failure = written=%t reason=%q, want written=false reason=store_failure", res.Written, res.Reason)
	}
	if string(res.Body) != "<html>fresh</html>" {
		t.Fatalf("write failure must still return the rendered response, body = %q", res.Body)
	}
}

// TestRememberRendererErrorPropagates asserts the only error Remember returns
// is a render-closure failure (which the caller must surface), not a cache
// degradation.
func TestRememberRendererErrorPropagates(t *testing.T) {
	gate := New(Config{Policy: enabledPolicy(), Reader: &fakeReader{store: map[string]string{}}, Writer: &fakeWriter{store: map[string]string{}}})
	if _, err := gate.Remember(context.Background(), defaultRequest(), func(context.Context) (RenderResult, error) {
		return RenderResult{}, errRenderBoom
	}); err == nil {
		t.Fatal("render failure must propagate")
	}
}

// --- Invalidator ---

func TestInvalidatorTagNames(t *testing.T) {
	cases := []struct {
		got  string
		want string
	}{
		{ContentTag("vod", 42), "content:vod:42"},
		{CategoryTag("art", 7), "category:art:7"},
		{SitemapShardTag(3), "sitemap:shard:3"},
		{TypeTag(9), "type:9"},
		{DomainTag("example.com"), "domain:example.com"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("tag = %q, want %q", c.got, c.want)
		}
	}
	if HomeTag != "home" {
		t.Errorf("HomeTag = %q, want home", HomeTag)
	}
	// Cross-package consistency: the map page shares the home tag (mappage.go).
	if HomeTag != mappage.HomeTag {
		t.Errorf("cachegate.HomeTag (%q) != mappage.HomeTag (%q)", HomeTag, mappage.HomeTag)
	}
}

func TestInvalidatorInvalidateContent(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{}}
	inv := NewInvalidator(f)
	if err := inv.InvalidateContent(context.Background(), "vod", 42, intPtr(7)); err != nil {
		t.Fatalf("InvalidateContent: %v", err)
	}
	want := []string{"content:vod:42", "category:vod:7", "home"}
	if len(f.calls) != len(want) {
		t.Fatalf("tags = %v, want %v", f.calls, want)
	}
	for i := range want {
		if f.calls[i] != want[i] {
			t.Fatalf("tags = %v, want %v", f.calls, want)
		}
	}
}

func TestInvalidatorInvalidateContentWithoutCategory(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{}}
	inv := NewInvalidator(f)
	if err := inv.InvalidateContent(context.Background(), "topic", 5, nil); err != nil {
		t.Fatalf("InvalidateContent: %v", err)
	}
	want := []string{"content:topic:5", "home"}
	if len(f.calls) != len(want) {
		t.Fatalf("tags = %v, want %v", f.calls, want)
	}
	for i := range want {
		if f.calls[i] != want[i] {
			t.Fatalf("tags = %v, want %v", f.calls, want)
		}
	}
}

func TestInvalidatorInvalidateHome(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{}}
	inv := NewInvalidator(f)
	if err := inv.InvalidateHome(context.Background()); err != nil {
		t.Fatalf("InvalidateHome: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "home" {
		t.Fatalf("tags = %v, want [home]", f.calls)
	}
}

func TestInvalidatorInvalidateType(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{}}
	inv := NewInvalidator(f)
	if err := inv.InvalidateType(context.Background(), 9); err != nil {
		t.Fatalf("InvalidateType: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "type:9" {
		t.Fatalf("tags = %v, want [type:9]", f.calls)
	}
}

func TestInvalidatorInvalidateDomainReturnsCount(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{"domain:example.com": 12}}
	inv := NewInvalidator(f)
	n, err := inv.InvalidateDomain(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("InvalidateDomain: %v", err)
	}
	if n != 12 {
		t.Fatalf("InvalidateDomain count = %d, want 12", n)
	}
	if len(f.calls) != 1 || f.calls[0] != "domain:example.com" {
		t.Fatalf("tags = %v, want [domain:example.com]", f.calls)
	}
}

func TestInvalidatorInvalidateSitemapShard(t *testing.T) {
	f := &fakeTagInvalidator{deleted: map[string]int{}}
	inv := NewInvalidator(f)
	if err := inv.InvalidateSitemapShard(context.Background(), 3); err != nil {
		t.Fatalf("InvalidateSitemapShard: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "sitemap:shard:3" {
		t.Fatalf("tags = %v, want [sitemap:shard:3]", f.calls)
	}
}

// TestInvalidatorFailureExplicit asserts an invalidation failure surfaces as an
// explicit error (cache.md §5/§8: invalidateTag must not silently drop),
// unlike the read/write degrade semantics.
func TestInvalidatorFailureExplicit(t *testing.T) {
	inv := NewInvalidator(&fakeTagInvalidator{err: errCacheBoom})
	if err := inv.InvalidateHome(context.Background()); err == nil {
		t.Fatal("InvalidateHome must return an explicit error on failure")
	}
	if _, err := inv.InvalidateDomain(context.Background(), "example.com"); err == nil {
		t.Fatal("InvalidateDomain must return an explicit error on failure")
	}
}

// TestInvalidatorNilStoreNoOp asserts a nil store is a safe no-op default
// (construction never panics; the integrator wires the real adapter).
func TestInvalidatorNilStoreNoOp(t *testing.T) {
	inv := NewInvalidator(nil)
	if err := inv.InvalidateHome(context.Background()); err != nil {
		t.Fatalf("nil store InvalidateHome = %v, want nil", err)
	}
	if n, err := inv.InvalidateDomain(context.Background(), "example.com"); err != nil || n != 0 {
		t.Fatalf("nil store InvalidateDomain = (%d, %v), want (0, nil)", n, err)
	}
}

func intPtr(i int) *int { return &i }
