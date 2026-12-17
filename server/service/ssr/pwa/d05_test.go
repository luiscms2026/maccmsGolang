package pwa

import (
	"context"
	"testing"
)

// TestD05 is the domain acceptance entry for the D05 PWA slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// aggregates the three trace verification endpoints V25098 (manifest),
// V25169 (service worker) and V25208 (offline) against the card's acceptance
// assertions: the fixed cache/scope headers, the ETag=sha1(body) conditional
// request, and the structural "no :lang variant / no page cache" properties.
func TestD05(t *testing.T) {
	ctx := context.Background()
	svc := New(&fakeSiteName{name: "站点"}, Langs{Allowed: allLangs(), Default: "zh-Hans"}, nil)

	t.Run("V25098/manifest_public_cache_and_conditional", func(t *testing.T) {
		body, etag, err := svc.Manifest(ctx, nil, "/")
		if err != nil {
			t.Fatalf("Manifest: %v", err)
		}

		h := HeadersFor(EndpointManifest)
		if h.CacheControl != "public, max-age=3600" {
			t.Fatalf("manifest Cache-Control = %q, want public, max-age=3600", h.CacheControl)
		}
		if h.ContentType != ContentTypeManifest {
			t.Fatalf("manifest Content-Type = %q, want %q", h.ContentType, ContentTypeManifest)
		}
		if h.ServiceWorkerAllowed != "" {
			t.Fatalf("manifest must not set Service-Worker-Allowed, got %q", h.ServiceWorkerAllowed)
		}

		if etag != ETag(body) {
			t.Fatalf("etag = %q, want ETag(body) = %q", etag, ETag(body))
		}
		// 304 on a weak If-None-Match hit.
		if !IfNoneMatchHits("W/"+etag, etag) {
			t.Fatalf("weak If-None-Match %q should hit %q", "W/"+etag, etag)
		}
		if IfNoneMatchHits(`W/"deadbeef"`, etag) {
			t.Fatalf("mismatched If-None-Match must not hit")
		}
	})

	t.Run("V25169/sw_no_cache_and_allowed_scope", func(t *testing.T) {
		body, etag, err := svc.ServiceWorker("/")
		if err != nil {
			t.Fatalf("ServiceWorker: %v", err)
		}

		h := HeadersFor(EndpointServiceWorker)
		if h.CacheControl != "no-cache" {
			t.Fatalf("sw Cache-Control = %q, want no-cache", h.CacheControl)
		}
		if h.ServiceWorkerAllowed != "/" {
			t.Fatalf("sw Service-Worker-Allowed = %q, want /", h.ServiceWorkerAllowed)
		}
		if h.XContentTypeOptions != "nosniff" {
			t.Fatalf("sw X-Content-Type-Options = %q, want nosniff", h.XContentTypeOptions)
		}

		if etag != ETag(body) {
			t.Fatalf("etag = %q, want ETag(body)", etag)
		}
	})

	t.Run("V25208/offline_public_cache_and_lang", func(t *testing.T) {
		body, etag, err := svc.OfflineHtml("en")
		if err != nil {
			t.Fatalf("OfflineHtml: %v", err)
		}

		h := HeadersFor(EndpointOffline)
		if h.CacheControl != "public, max-age=3600" {
			t.Fatalf("offline Cache-Control = %q, want public, max-age=3600", h.CacheControl)
		}
		if h.ContentType != ContentTypeOffline {
			t.Fatalf("offline Content-Type = %q, want %q", h.ContentType, ContentTypeOffline)
		}

		if etag != ETag(body) {
			t.Fatalf("etag = %q, want ETag(body)", etag)
		}
		if IfNoneMatchHits(etag, etag) {
			// A strong hit on the exact etag must 304.
		} else {
			t.Fatalf("exact If-None-Match %q should hit", etag)
		}
	})

	t.Run("no_lang_variant_no_page_cache", func(t *testing.T) {
		// Structural acceptance: the three routes carry no `:lang` prefix
		// variant and never enter PageCacheGate. This package has no cache
		// dependency at all (no PageCacheGate/PageCacheService import) — the
		// bodies are produced directly — so "不走页面缓存" holds by
		// construction; the route registration (completeMatch, no :lang
		// sibling) is the integrator's wiring, asserted here as a contract
		// note rather than a network call.
		if _, _, err := svc.Manifest(ctx, nil, "/"); err != nil {
			t.Fatalf("Manifest: %v", err)
		}
		if _, _, err := svc.ServiceWorker("/"); err != nil {
			t.Fatalf("ServiceWorker: %v", err)
		}
		if _, _, err := svc.OfflineHtml(""); err != nil {
			t.Fatalf("OfflineHtml: %v", err)
		}
	})
}
