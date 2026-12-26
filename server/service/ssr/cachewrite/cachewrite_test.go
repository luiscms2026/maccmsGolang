package cachewrite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachepolicy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagekey"
)

// fixedNow is an arbitrary fixed clock used to make licence-expiry assertions
// deterministic.
var fixedNow = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

func enabledPolicy() cachepolicy.Policy {
	return cachepolicy.New(cachepolicy.Config{Enabled: true})
}

func defaultLicense() License {
	return License{
		Domain:       "example.com",
		Lang:         "zh-Hans",
		Route:        "/vod/42",
		Query:        map[string]any{"page": "2"},
		AllowedKeys:  []string{"page"},
		TemplatePack: "default",
		Req:          cachepolicy.Request{},
		PageType:     cachepolicy.PageDetail,
		Version:      5,
		ExpiresAt:    fixedNow.Add(time.Hour),
	}
}

func defaultRequest() Request {
	return Request{
		License:     defaultLicense(),
		Body:        []byte("<html>rendered</html>"),
		ContentType: "text/html; charset=utf-8",
		Status:      200,
		Cacheable:   true,
	}
}

// expectedKey returns the canonical key the server must derive for a licence
// (computed independently with pagekey, so the test does not just mirror the
// implementation's own path).
func expectedKey(lic License) (string, error) {
	return pagekey.KeyFromDomain(lic.Domain, lic.Lang, lic.Route, lic.Query, lic.AllowedKeys, lic.Req.Authenticated, pagekey.TemplateKeyComponent(lic.TemplatePack, lic.HTMLDir, lic.AdsVariant))
}

type stubState struct {
	state State
	err   error
	calls int
}

func (s *stubState) Check(context.Context, License) (State, error) {
	s.calls++
	return s.state, s.err
}

type failingStore struct{ err error }

func (f failingStore) Put(context.Context, string, Version, Payload, time.Duration) (bool, error) {
	return false, f.err
}

type record struct {
	key     string
	version Version
	payload Payload
	ttl     time.Duration
}

type recordingStore struct{ calls []record }

func (r *recordingStore) Put(_ context.Context, key string, version Version, payload Payload, ttl time.Duration) (bool, error) {
	r.calls = append(r.calls, record{key: key, version: version, payload: payload, ttl: ttl})
	return true, nil
}

func newService(store Store, checker StateChecker, policy cachepolicy.Policy, maxBody int) *Service {
	return New(Config{Policy: policy, Store: store, State: checker, Now: func() time.Time { return fixedNow }, MaxBodyBytes: maxBody})
}

// TestWriteStoresRenderedResponse asserts the happy path: a valid licence
// produces a written entry under the server-derived key with the rendered
// bytes and the v11 html response type.
func TestWriteStoresRenderedResponse(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	out := svc.Write(context.Background(), defaultRequest())
	if !out.Written || out.Reason != ReasonWritten {
		t.Fatalf("Write() = written=%t reason=%q, want written=true reason=written", out.Written, out.Reason)
	}
	if string(out.Body) != "<html>rendered</html>" || out.ContentType != "text/html; charset=utf-8" {
		t.Fatalf("Write() returned body=%q content_type=%q, want the generated response verbatim", out.Body, out.ContentType)
	}

	key, err := expectedKey(defaultLicense())
	if err != nil {
		t.Fatalf("expectedKey() error = %v", err)
	}
	if store.Len() != 1 || !store.Has(key) {
		t.Fatalf("store holds %d keys, has(expected)=%v; want exactly the derived key %q", store.Len(), store.Has(key), key)
	}
	payload, version, ok := store.Get(key)
	if !ok || version != 5 {
		t.Fatalf("store.Get(%q) = version %d, ok %v; want version 5", key, version, ok)
	}
	if string(payload.Body) != "<html>rendered</html>" || payload.ResponseType != ResponseTypeHTML {
		t.Fatalf("stored payload = %+v, want body rendered and response_type html", payload)
	}
}

// TestWriteDerivesKeyServerSide asserts the anti-arbitrary-key contract: the
// caller has no key field, the server derives the key from the trusted
// licence fields, and a non-whitelisted query key never enters it.
func TestWriteDerivesKeyServerSide(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Query = map[string]any{"page": "2", "evil": "injected", "utm_campaign": "junk"}

	out := svc.Write(context.Background(), req)
	if !out.Written {
		t.Fatalf("Write() = %+v, want written", out)
	}

	want, err := expectedKey(req.License)
	if err != nil {
		t.Fatalf("expectedKey() error = %v", err)
	}
	if store.Len() != 1 {
		t.Fatalf("store holds %d keys, want 1 (junk parameters must not fan out keys)", store.Len())
	}
	if !store.Has(want) {
		t.Fatalf("store missing derived key %q", want)
	}
	payload, _, ok := store.Get(want)
	if !ok {
		t.Fatalf("store.Get(%q) not found", want)
	}
	if strings.Contains(want, "evil") || strings.Contains(want, "utm_campaign") {
		t.Fatalf("derived key %q contains a non-whitelisted parameter", want)
	}
	if strings.Contains(string(payload.Body), "injected") {
		t.Fatalf("payload unexpectedly contains injected query value")
	}
}

// TestWriteDiscardsVersionMismatch asserts a stale tag version is discarded
// without polluting the cache.
func TestWriteDiscardsVersionMismatch(t *testing.T) {
	store := NewMemoryStore()
	// Current tag version 9, licence carries the old version 5.
	svc := newService(store, &stubState{state: State{Version: 9, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonVersionStale {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=version_stale", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after a stale write, want 0 (no cache-key pollution)", store.Len())
	}
	if string(out.Body) != "<html>rendered</html>" {
		t.Fatalf("discarded write must still return the generated response, got %q", out.Body)
	}
}

// TestWriteDiscardsFutureVersionMismatch is the reverse version-mismatch
// counter-example: a licence carrying a version newer than the authoritative
// state is also a mismatch (not just a stale lower version) and must be
// discarded, otherwise a forged/future version could poison the key and block
// legitimate writes until the real version catches up.
func TestWriteDiscardsFutureVersionMismatch(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Version = 7 // newer than authoritative state version 5
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonVersionStale {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=version_stale", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after a future-version write, want 0", store.Len())
	}
	if string(out.Body) != "<html>rendered</html>" {
		t.Fatalf("discarded write must still return the generated response, got %q", out.Body)
	}
}

// TestWriteKeySeparatesHTMLDirAndAdsVariant asserts the sixth key component
// keeps the pack/html_dir/ads-variant dimensions distinct (cache.md §3,
// templateKeyComponent): two renders of the same route with different carrier
// html dir or ads variant must never share a cache key.
func TestWriteKeySeparatesHTMLDirAndAdsVariant(t *testing.T) {
	checker := &stubState{state: State{Version: 5, Online: true}}

	base := defaultRequest()
	base.License.TemplatePack = "default"
	htmlVariant := defaultRequest()
	htmlVariant.License.HTMLDir = "pc"
	adsVariant := defaultRequest()
	adsVariant.License.AdsVariant = "campaign"

	keys := make([]string, 0, 3)
	for _, req := range []Request{base, htmlVariant, adsVariant} {
		store := NewMemoryStore()
		svc := newService(store, checker, enabledPolicy(), 0)
		out := svc.Write(context.Background(), req)
		if !out.Written {
			t.Fatalf("Write(%+v) = %+v, want written", req.License, out)
		}
		want, err := expectedKey(req.License)
		if err != nil {
			t.Fatalf("expectedKey: %v", err)
		}
		if !store.Has(want) {
			t.Fatalf("store missing derived key %q for HTMLDir=%q AdsVariant=%q", want, req.License.HTMLDir, req.License.AdsVariant)
		}
		keys = append(keys, want)
	}
	if keys[0] == keys[1] || keys[0] == keys[2] || keys[1] == keys[2] {
		t.Fatalf("template key variants collided: %v", keys)
	}
}

// TestWriteDiscardsOfflineLicense asserts a 下架 (offline) licence is discarded
// without polluting the cache.
func TestWriteDiscardsOfflineLicense(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: false}}, enabledPolicy(), 0)

	out := svc.Write(context.Background(), defaultRequest())

	if out.Written || out.Reason != ReasonOffline {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=offline", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after an offline write, want 0", store.Len())
	}
}

// TestWriteDiscardsExpiredLicense asserts an expired licence is discarded.
func TestWriteDiscardsExpiredLicense(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.ExpiresAt = fixedNow.Add(-time.Second) // already past
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonLicenseExpired {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=license_expired", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after an expired licence, want 0", store.Len())
	}

	// A zero ExpiresAt (no lease) is also expired.
	req.License.ExpiresAt = time.Time{}
	out = svc.Write(context.Background(), req)
	if out.Written || out.Reason != ReasonLicenseExpired {
		t.Fatalf("zero expiry: Write() = written=%t reason=%q, want discarded as expired", out.Written, out.Reason)
	}
}

// TestWriteDiscardsOversizedResponse asserts the response-size ceiling.
func TestWriteDiscardsOversizedResponse(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 8)

	req := defaultRequest()
	req.Body = []byte("0123456789") // 10 bytes > 8
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonTooLarge {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=response_too_large", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys after an oversized response, want 0", store.Len())
	}
}

// TestWriteDiscardsIneligible asserts the eligibility re-checks: master switch,
// the shared flag, non-200 status, non-cacheable, and the preview/popedom
// bypass all discard the write (while still returning the response).
func TestWriteDiscardsIneligible(t *testing.T) {
	cases := []struct {
		name   string
		policy cachepolicy.Policy
		mutate func(*Request)
		want   Reason
	}{
		{
			name:   "cache disabled",
			policy: cachepolicy.New(cachepolicy.Config{Enabled: false}),
			want:   ReasonDisabled,
		},
		{
			name:   "authenticated with default disable_for_authenticated",
			policy: enabledPolicy(),
			mutate: func(r *Request) { r.License.Req.Authenticated = true },
			want:   ReasonNotShared,
		},
		{
			name:   "non-200 status",
			policy: enabledPolicy(),
			mutate: func(r *Request) { r.Status = 404 },
			want:   ReasonNon200,
		},
		{
			name:   "non-cacheable",
			policy: enabledPolicy(),
			mutate: func(r *Request) { r.Cacheable = false },
			want:   ReasonNotCacheable,
		},
		{"htmx bypass", enabledPolicy(), func(r *Request) { r.License.Req.HtmxRequest = true }, ReasonBypass},
		{"ajax bypass", enabledPolicy(), func(r *Request) { r.License.Req.AjaxTemplate = true }, ReasonBypass},
		{
			name:   "theme designer preview bypass",
			policy: enabledPolicy(),
			mutate: func(r *Request) { r.License.Req.ThemeDesignPreview = true },
			want:   ReasonBypass,
		},
		{
			name:   "popedom filter bypass",
			policy: enabledPolicy(),
			mutate: func(r *Request) { r.License.Req.Authenticated = true; r.License.Req.PopedomFilter = true },
			want:   ReasonBypass,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, tc.policy, 0)
			req := defaultRequest()
			if tc.mutate != nil {
				tc.mutate(&req)
			}
			out := svc.Write(context.Background(), req)
			if out.Written || out.Reason != tc.want {
				t.Fatalf("Write() = written=%t reason=%q, want written=false reason=%q", out.Written, out.Reason, tc.want)
			}
			if store.Len() != 0 {
				t.Fatalf("store holds %d keys, want 0", store.Len())
			}
			if string(out.Body) != "<html>rendered</html>" {
				t.Fatalf("ineligible write must still return the generated response, got %q", out.Body)
			}
		})
	}
}

// TestWriteFailureReturnsGeneratedResponse asserts the core recovery invariant:
// a failed backfill (store error) still returns the generated response — never
// an error the HTTP layer would surface as a 500.
func TestWriteFailureReturnsGeneratedResponse(t *testing.T) {
	boom := errors.New("valkey unavailable")
	svc := newService(failingStore{err: boom}, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonStoreFailure {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=store_failure", out.Written, out.Reason)
	}
	if string(out.Body) != "<html>rendered</html>" || out.ContentType != "text/html; charset=utf-8" {
		t.Fatalf("store failure must return the generated response verbatim, got body=%q type=%q", out.Body, out.ContentType)
	}
}

// TestWriteStateCheckFailureFailsClosed asserts that when the authoritative
// state re-check is unavailable, the server fails closed (no write) but still
// returns the generated response.
func TestWriteStateCheckFailureFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{err: errors.New("db unavailable")}, enabledPolicy(), 0)

	out := svc.Write(context.Background(), defaultRequest())

	if out.Written || out.Reason != ReasonStateUnavailable {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=state_unavailable", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys, want 0 (fail closed)", store.Len())
	}
	if string(out.Body) != "<html>rendered</html>" {
		t.Fatalf("state-check failure must still return the generated response, got %q", out.Body)
	}
}

// TestWriteInvalidDomain asserts an empty domain never produces a key and is
// discarded without writing.
func TestWriteInvalidDomain(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Domain = ""
	out := svc.Write(context.Background(), req)

	if out.Written || out.Reason != ReasonInvalidDomain {
		t.Fatalf("Write() = written=%t reason=%q, want written=false reason=invalid_domain", out.Written, out.Reason)
	}
	if store.Len() != 0 {
		t.Fatalf("store holds %d keys, want 0", store.Len())
	}
}

// TestWriteOldVersionDoesNotOverwriteNewer asserts the compare-and-set: after
// version 5 is persisted, a delayed version-3 backfill is rejected by the
// store and must not clobber the newer render (旧版本回填不覆盖新版).
func TestWriteOldVersionDoesNotOverwriteNewer(t *testing.T) {
	store := NewMemoryStore()
	checker := &stubState{state: State{Version: 5, Online: true}}
	svc := newService(store, checker, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Version = 5
	first := svc.Write(context.Background(), req)
	if !first.Written {
		t.Fatalf("first write = %+v, want written", first)
	}

	// Simulate a backfill whose state re-check observed the *old* version 3
	// (e.g. raced with a content commit), while the store already holds 5.
	checker.state = State{Version: 3, Online: true}
	req.License.Version = 3
	req.Body = []byte("STALE-BACKFILL")
	second := svc.Write(context.Background(), req)
	if second.Written || second.Reason != ReasonStoreSkipped {
		t.Fatalf("old backfill = written=%t reason=%q, want written=false reason=store_skipped", second.Written, second.Reason)
	}

	key, err := expectedKey(defaultLicense())
	if err != nil {
		t.Fatalf("expectedKey() error = %v", err)
	}
	payload, version, ok := store.Get(key)
	if !ok || version != 5 {
		t.Fatalf("store entry = version %d ok %v, want version 5 still present", version, ok)
	}
	if string(payload.Body) != "<html>rendered</html>" {
		t.Fatalf("newer render was overwritten by the stale backfill: %q", payload.Body)
	}
}

// TestStoreCompareAndSet pins the MemoryStore CAS contract directly.
func TestStoreCompareAndSet(t *testing.T) {
	store := NewMemoryStore()
	ctx := context.Background()
	ttl := time.Second
	p5 := Payload{Body: []byte("five"), ResponseType: ResponseTypeHTML}

	if written, _ := store.Put(ctx, "k", 5, p5, ttl); !written {
		t.Fatal("first write must land")
	}
	// Same version is not re-written (strictly-lower required).
	if written, _ := store.Put(ctx, "k", 5, Payload{Body: []byte("five-again")}, ttl); written {
		t.Fatal("same-version re-write must be skipped")
	}
	// An older version must not overwrite.
	if written, _ := store.Put(ctx, "k", 3, Payload{Body: []byte("three")}, ttl); written {
		t.Fatal("older version must not overwrite")
	}
	if _, version, _ := store.Get("k"); version != 5 {
		t.Fatalf("stored version = %d, want 5", version)
	}
	// A newer version overwrites.
	if written, _ := store.Put(ctx, "k", 7, Payload{Body: []byte("seven")}, ttl); !written {
		t.Fatal("newer version must overwrite")
	}
	if payload, version, _ := store.Get("k"); version != 7 || string(payload.Body) != "seven" {
		t.Fatalf("stored = %d %q, want 7 seven", version, payload.Body)
	}
}

// TestWriteCarriesDomainAndLicenseTags asserts the stored payload registers
// the mandatory domain:{domain} tag plus the licensed content tags (deduped,
// order preserved) so the write can be invalidated by tag per cache.md §5.
func TestWriteCarriesDomainAndLicenseTags(t *testing.T) {
	rec := &recordingStore{}
	svc := newService(rec, &stubState{state: State{Version: 5, Online: true}}, enabledPolicy(), 0)

	req := defaultRequest()
	req.License.Tags = []string{"content:vod:42", "home", "content:vod:42", ""}
	out := svc.Write(context.Background(), req)
	if !out.Written {
		t.Fatalf("Write() = %+v, want written", out)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("store called %d times, want 1", len(rec.calls))
	}
	got := rec.calls[0].payload.Tags
	want := []string{"domain:example.com", "content:vod:42", "home"}
	if len(got) != len(want) {
		t.Fatalf("payload tags = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("payload tags = %v, want %v", got, want)
		}
	}
}

// TestWriteForwardsTTLAndResponseType asserts the write passes the policy TTL
// and the v11 response_type derived from the content type to the store.
func TestWriteForwardsTTLAndResponseType(t *testing.T) {
	policy := cachepolicy.New(cachepolicy.Config{Enabled: true, TTLCategory: 300})
	rec := &recordingStore{}
	svc := newService(rec, &stubState{state: State{Version: 5, Online: true}}, policy, 0)

	req := defaultRequest()
	req.License.PageType = cachepolicy.PageCategory
	req.ContentType = "application/json; charset=utf-8"
	req.Body = []byte(`{"ok":true}`)
	out := svc.Write(context.Background(), req)
	if !out.Written {
		t.Fatalf("Write() = %+v, want written", out)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("store called %d times, want 1", len(rec.calls))
	}
	c := rec.calls[0]
	if c.ttl != 300*time.Second {
		t.Fatalf("ttl = %v, want 300s (TTLCategory)", c.ttl)
	}
	if c.payload.ResponseType != ResponseTypeJSON {
		t.Fatalf("response_type = %q, want json", c.payload.ResponseType)
	}
	if c.version != 5 {
		t.Fatalf("version = %d, want 5", c.version)
	}
}

// TestResponseTypeMapping pins the content-type → response_type mapping.
func TestResponseTypeMapping(t *testing.T) {
	cases := map[string]string{
		"text/html; charset=utf-8": ResponseTypeHTML,
		"application/json":         ResponseTypeJSON,
		"application/ld+json":      ResponseTypeJSON,
		"application/xml":          ResponseTypeHTML,
		"":                         ResponseTypeHTML,
	}
	for contentType, want := range cases {
		if got := responseType(contentType); got != want {
			t.Errorf("responseType(%q) = %q, want %q", contentType, got, want)
		}
	}
}
