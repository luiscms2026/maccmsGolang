package pagecache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// fixedNow is an arbitrary fixed clock so licence-expiry assertions are
// deterministic.
var fixedNow = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// enabledPolicy is the cache policy used by the adapter tests: caching enabled,
// the v11 default disable_for_authenticated=true kept.
func enabledPolicy() cachepolicy.Policy {
	return cachepolicy.New(cachepolicy.Config{Enabled: true})
}

// stubState is a fixed authoritative-state re-check: version 5, online.
type stubState struct{ state cachewrite.State }

func (s *stubState) Check(context.Context, cachewrite.License) (cachewrite.State, error) {
	return s.state, nil
}

// failingStore always fails Put, to prove a backfill failure never becomes a
// 5xx at the HTTP boundary.
type failingStore struct{ err error }

func (f failingStore) Put(context.Context, string, cachewrite.Version, cachewrite.Payload, time.Duration) (bool, error) {
	return false, f.err
}

// newTestHandler builds the real adapter over a real cachewrite.Service backed
// by an in-memory store, and returns both so tests can assert what was
// actually persisted end-to-end (no mock service).
func newTestHandler() (*Handler, *cachewrite.MemoryStore) {
	store := cachewrite.NewMemoryStore()
	svc := cachewrite.New(cachewrite.Config{
		Policy: enabledPolicy(),
		Store:  store,
		State:  &stubState{state: cachewrite.State{Version: 5, Online: true}},
		Now:    func() time.Time { return fixedNow },
	})
	return NewHandler(svc), store
}

// newFailingHandler builds the adapter over a service whose store always
// fails.
func newFailingHandler() *Handler {
	svc := cachewrite.New(cachewrite.Config{
		Policy: enabledPolicy(),
		Store:  failingStore{err: errors.New("valkey unavailable")},
		State:  &stubState{state: cachewrite.State{Version: 5, Online: true}},
		Now:    func() time.Time { return fixedNow },
	})
	return NewHandler(svc)
}

// validRequest is a canonical cacheable guest render of a public page.
func validRequest() Request {
	return Request{
		License: License{
			Domain:       "example.com",
			Lang:         "zh-Hans",
			Route:        "/vod/42",
			Query:        map[string]any{"page": "2"},
			AllowedKeys:  []string{"page"},
			TemplatePack: "default",
			Req:          RequestContext{},
			PageType:     "detail",
			Version:      5,
			ExpiresAt:    fixedNow.Add(time.Hour),
		},
		Body:        []byte("<html>rendered</html>"),
		ContentType: "text/html; charset=utf-8",
		Status:      200,
		Cacheable:   true,
	}
}

// expectedKey computes the canonical key independently via pagekey, so the
// test does not mirror the adapter's own path.
func expectedKey(lic License) (string, error) {
	return pagekey.KeyFromDomain(lic.Domain, lic.Lang, lic.Route, lic.Query, lic.AllowedKeys, lic.Req.Authenticated, pagekey.TemplateKeyComponent(lic.TemplatePack, lic.HTMLDir, lic.AdsVariant))
}

// post encodes req as JSON and drives the real handler.
func post(t *testing.T, h *Handler, req Request) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, InternalCachePath, bytes.NewReader(payload))
	httpReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, httpReq)
	return rec
}

// assertErrorEnvelope asserts the plain-JSON {"error": code} envelope shared
// with the internal resolve endpoint, together with its Content-Type. The SSR
// client maps every non-2xx of both internal endpoints through this one
// machine code, so the body and content type are part of the client contract
// (错误响应与客户端一致).
func assertErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d", rec.Code, status)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q, want application/json; charset=utf-8", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %v (body %q)", err, rec.Body.String())
	}
	if body["error"] != code {
		t.Fatalf("error code = %q, want %q (body %q)", body["error"], code, rec.Body.String())
	}
}

// TestHandlerStoresCacheableResponse drives the happy path end-to-end: a
// cacheable 200 render of a public page is written under the server-derived
// key and the generated response is replayed verbatim.
func TestHandlerStoresCacheableResponse(t *testing.T) {
	h, store := newTestHandler()
	rec := post(t, h, validRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("content-type = %q, want text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	}
	if rec.Body.String() != "<html>rendered</html>" {
		t.Fatalf("body = %q, want the generated response verbatim", rec.Body.String())
	}

	key, err := expectedKey(validRequest().License)
	if err != nil {
		t.Fatalf("expectedKey: %v", err)
	}
	if store.Len() != 1 || !store.Has(key) {
		t.Fatalf("store holds %d keys, has(expected)=%v; want exactly derived key %q", store.Len(), store.Has(key), key)
	}
	payload, version, ok := store.Get(key)
	if !ok || version != 5 {
		t.Fatalf("store.Get(%q) = version %d ok %v, want version 5", key, version, ok)
	}
	if string(payload.Body) != "<html>rendered</html>" || payload.ResponseType != cachewrite.ResponseTypeHTML {
		t.Fatalf("stored payload = %+v, want rendered body and response_type html", payload)
	}
}

// TestHandlerPrivatePageNotWritten asserts the core "私有页面不得写" invariant
// through the HTTP boundary: a render that declared itself non-cacheable (the
// v11 access-password detail page) is replayed to the caller but never written
// to the shared cache.
func TestHandlerPrivatePageNotWritten(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.Cacheable = false // private page: cacheable !== true

	rec := post(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (private render still returns its body)", rec.Code)
	}
	if rec.Body.String() != "<html>rendered</html>" {
		t.Fatalf("body = %q, want generated response verbatim", rec.Body.String())
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after a private (non-cacheable) write, want 0", store.Len())
	}
}

// TestHandlerAuthenticatedNotWritten asserts the v11 default
// disable_for_authenticated=true: a logged-in render is never published to the
// shared cache, even though the response is replayed.
func TestHandlerAuthenticatedNotWritten(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.License.Req.Authenticated = true

	rec := post(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after an authenticated write, want 0", store.Len())
	}
}

// TestHandlerMemberGroupFilterNotWritten asserts the member-group filter
// (popedom) bypass is preserved through the adapter: an authenticated render
// under content_list.popedom_filter must never leak personalised listings
// into the shared cache.
func TestHandlerMemberGroupFilterNotWritten(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.License.Req.Authenticated = true
	req.License.Req.PopedomFilter = true

	rec := post(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after a popedom-filtered write, want 0", store.Len())
	}
}

// TestHandlerPreviewNotWritten asserts the theme-designer preview bypass is
// preserved: a preview render is never written.
func TestHandlerPreviewNotWritten(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.License.Req.ThemeDesignPreview = true

	rec := post(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after a preview write, want 0", store.Len())
	}
}

// TestHandlerStoreFailureStillReturnsResponse asserts the recovery invariant:
// a failed backfill (store error) still returns the generated 200 response,
// never a 5xx the SSR would turn into a controlled error page.
func TestHandlerStoreFailureStillReturnsResponse(t *testing.T) {
	h := newFailingHandler()
	rec := post(t, h, validRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (store failure must not become a 5xx)", rec.Code)
	}
	if rec.Body.String() != "<html>rendered</html>" {
		t.Fatalf("body = %q, want the generated response verbatim on store failure", rec.Body.String())
	}
}

// TestHandlerForwardsAllKeyDimensions asserts the adapter forwards every
// key-affecting licence field (template pack, html_dir, ads variant, the
// authenticated bit) so the server derives the exact v11 six-component key.
func TestHandlerForwardsAllKeyDimensions(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.License.TemplatePack = "default"
	req.License.HTMLDir = "pc"
	req.License.AdsVariant = "campaign"
	req.License.Req.Authenticated = false
	// authenticated=false here so the write is permitted (disable_for_authenticated
	// would otherwise discard it); the key still records auth0.

	rec := post(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	key, err := expectedKey(req.License)
	if err != nil {
		t.Fatalf("expectedKey: %v", err)
	}
	if !store.Has(key) {
		t.Fatalf("store missing derived key %q (html_dir/ads_variant not forwarded)", key)
	}
}

// TestHandlerMethodNotAllowed asserts the endpoint is POST-only.
func TestHandlerMethodNotAllowed(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, InternalCachePath, nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}
	if rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("Allow = %q, want POST", rec.Header().Get("Allow"))
	}
	// 405 is a plain-text http.Error, exactly like the resolve endpoint's
	// POST-only guard, so the SSR client's uniform non-2xx handling covers
	// both internal endpoints (客户端一致).
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("GET content-type = %q, want text/plain; charset=utf-8 (resolve-consistent)", ct)
	}
	if rec.Body.String() != "method not allowed\n" {
		t.Fatalf("GET body = %q, want the resolve-consistent method-not-allowed text", rec.Body.String())
	}
}

// TestHandlerWrongPath asserts the handler answers only its own path.
func TestHandlerWrongPath(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/pages/resolve", bytes.NewReader([]byte("{}"))))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong-path status = %d, want 404", rec.Code)
	}
	// 404 is the same plain-text http.NotFound body the resolve endpoint
	// emits, so the SSR client's uniform non-2xx handling is consistent
	// across both internal endpoints.
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("wrong-path content-type = %q, want text/plain; charset=utf-8 (resolve-consistent)", ct)
	}
	if rec.Body.String() != "404 page not found\n" {
		t.Fatalf("wrong-path body = %q, want the resolve-consistent not-found text", rec.Body.String())
	}
}

// TestHandlerBadJSON asserts malformed input is a controlled 400 in the same
// {"error": code} envelope the resolve endpoint uses (客户端一致).
func TestHandlerBadJSON(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, InternalCachePath, bytes.NewReader([]byte("{")))
	h.ServeHTTP(rec, httpReq)

	assertErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")
}

// TestHandlerNilBodyRejected asserts an empty body is a controlled 400, not a
// panic.
func TestHandlerNilBodyRejected(t *testing.T) {
	h, _ := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, InternalCachePath, nil))

	assertErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")
}

// TestHandlerOversizedRequestRejected asserts a body larger than the request
// ceiling is rejected before decoding (controlled 400), never cached.
func TestHandlerOversizedRequestRejected(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.Body = make([]byte, maxRequestBodyBytes+1) // > request ceiling
	rec := post(t, h, req)

	assertErrorEnvelope(t, rec, http.StatusBadRequest, "invalid_request")
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after an oversized request, want 0", store.Len())
	}
}

// TestHandlerJSONBodyRoundTrip pins the wire body encoding: []byte is
// base64-encoded in JSON (the same convention as resolve's Response.Body), so
// a binary render round-trips byte-for-byte through the handler.
func TestHandlerJSONBodyRoundTrip(t *testing.T) {
	h, store := newTestHandler()
	req := validRequest()
	req.Body = []byte{0x00, 0xff, 0x01, '<', 'h', 't', 'm', 'l', '>', '0', '0'}
	rec := post(t, h, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), req.Body) {
		t.Fatalf("body round-trip = %v, want %v (binary body not preserved)", rec.Body.Bytes(), req.Body)
	}
	key, err := expectedKey(req.License)
	if err != nil {
		t.Fatalf("expectedKey: %v", err)
	}
	payload, _, ok := store.Get(key)
	if !ok || !bytes.Equal(payload.Body, req.Body) {
		t.Fatalf("stored body = %v ok %v, want %v", payload.Body, ok, req.Body)
	}
}
