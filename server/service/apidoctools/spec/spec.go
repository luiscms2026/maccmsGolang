// Package spec implements the D17 「公开 spec 与后台 API 文档」 slice: the
// OpenApiSpecService.Filtered (公开 /openapi/v1/spec 的裸 OpenAPI 3.1 文档，
// 仅保留 tags 命中 openapi-v1 的路径) and the ApiDocSpecService.Spec (后台
// /admin/api-doc/openapi 的 API 文档，按请求 host 计算 server，带查询串即 422).
//
// Both documents derive from the single embedded contract source (v11 取舍 5:
// 一份契约派生可见子集，不手写第二份文档；手写必然漂移). The source is a
// subset of the v11 `docs/contracts/openapi.yaml`, baked into the binary via
// `//go:embed` (contract.go), so no runtime file path is consulted. Filtered
// keeps only the openapi-v1 subset (never /admin/* or /api/*); Spec keeps only
// the /api/* subset (the 前台原生接口 surface).
//
// Caching (v11 OpenApiSpecService / ApiDocSpecService): the documents only
// change when the release changes, so they are cached in Valkey with TTL 3600s
// and need no precise invalidation. A cache read failure degrades to a fresh
// parse without write-back (公开文档端点不能因缓存基础设施故障而 500); a cache
// write failure is non-fatal (the document is correct, just not cached).
//
// The package is self-contained and pure: it registers no HTTP route and no
// permission point. The api_doc.read permission registration for
// /admin/api-doc/openapi is left to the integrator (task S61700 scope). The
// "带查询串即 422" check that v11 does in ApiDoc::openapi
// (app/admin/controller/ApiDoc.php: `$this->request->get() !== []`) is folded
// into Spec so the slice is defensive and unit-testable on its own: Spec
// inspects the base URL it is given and rejects any URL that carries a query
// component, returning the exact machine code the controller would
// (validation_failed, 422).
package spec

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Cache keys and TTLs mirroring v11 OpenApiSpecService (CACHE_KEY /
// CACHE_TTL_SECONDS) and ApiDocSpecService (CACHE_PREFIX / CACHE_TTL_SECONDS).
const (
	// SpecCacheKey is the public spec cache key (`openapi:spec:v1`).
	SpecCacheKey = "openapi:spec:v1"
	// SpecCacheTTL is the public spec cache retention (3600s).
	SpecCacheTTL = 3600 * time.Second

	// ApiDocCachePrefix is the admin API doc cache key prefix. The full key is
	// `apidoc:spec:{md5(baseURL)}` (v11 CACHE_PREFIX . md5(baseUrl)).
	ApiDocCachePrefix = "apidoc:spec:"
	// ApiDocCacheTTL is the admin API doc cache retention (3600s).
	ApiDocCacheTTL = 3600 * time.Second
)

// CodeValidationFailed is the v11 validation_failed machine string (422): the
// admin API doc endpoint was called with a non-empty query string.
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed is returned by ApiDocSpecService.Spec when the base URL
// carries a query string (v11 ApiDoc::openapi rejects any query params with
// ValidationFailed → 422). It is returned directly (unwrapped) so callers can
// use errors.Is.
var ErrValidationFailed = errors.New("apidoctools/spec: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's rejections. It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// HTTPStatus maps err to its HTTP status. validation_failed → 422; anything
// else (an infrastructure error surfaced by Filtered/Spec) → 500.
func HTTPStatus(err error) int {
	switch Code(err) {
	case CodeValidationFailed:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// OpenApiSpecService derives the public spec (GET /openapi/v1/spec) from the
// single embedded contract source. A single instance may be shared across
// goroutines; the Cache backing it must be safe for concurrent use.
type OpenApiSpecService struct {
	cache Cache
}

// NewOpenApiSpecService returns an OpenApiSpecService backed by cache. A nil
// cache falls back to a no-op (always-miss) cache, keeping Filtered correct
// without any cache.
func NewOpenApiSpecService(cache Cache) *OpenApiSpecService {
	if cache == nil {
		cache = noopCache{}
	}
	return &OpenApiSpecService{cache: cache}
}

// Filtered returns the filtered OpenAPI 3.1 document (v11
// OpenApiSpecService::filtered): only paths with at least one HTTP method
// tagged `openapi-v1` are kept; /admin/* and /api/* paths never appear. The
// openapi/info/servers/components sections are passed through verbatim (they
// carry no endpoint path information and keep `$ref` resolution intact). The
// result is cached under SpecCacheKey for SpecCacheTTL.
//
// Degradation (v11 阶段 19V-2): a cache read failure is treated as a miss and
// the document is re-parsed directly, with no write-back attempt (the cache is
// known-down); a cache write failure is dropped (non-fatal).
//
// The returned map is the bare document (no {status,data,trace_id} envelope),
// ready to be marshalled to JSON by the HTTP adapter.
func (s *OpenApiSpecService) Filtered(ctx context.Context) (map[string]any, error) {
	cached, ok, err := s.cache.Get(ctx, SpecCacheKey)
	if err != nil {
		// Read failure → treat as miss, direct parse, no write-back.
		return s.buildFiltered()
	}
	if ok {
		return cached, nil
	}

	result, err := s.buildFiltered()
	if err != nil {
		return nil, err
	}

	// A cache write failure is non-fatal: the document is correct, just not
	// cached.
	_ = s.cache.Put(ctx, SpecCacheKey, result, SpecCacheTTL)
	return result, nil
}

func (s *OpenApiSpecService) buildFiltered() (map[string]any, error) {
	doc, err := parseContract()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"openapi":    doc["openapi"],
		"info":       doc["info"],
		"servers":    doc["servers"],
		"paths":      filterExternalPaths(doc),
		"components": doc["components"],
	}, nil
}

// ApiDocSpecService derives the admin API doc (GET /admin/api-doc/openapi)
// from the single embedded contract source. A single instance may be shared
// across goroutines; the Cache backing it must be safe for concurrent use.
type ApiDocSpecService struct {
	cache Cache
}

// NewApiDocSpecService returns an ApiDocSpecService backed by cache. A nil
// cache falls back to a no-op (always-miss) cache.
func NewApiDocSpecService(cache Cache) *ApiDocSpecService {
	if cache == nil {
		cache = noopCache{}
	}
	return &ApiDocSpecService{cache: cache}
}

// Spec returns the admin API doc for the given base URL (v11
// ApiDocSpecService::spec). baseURL is the current request's origin — scheme,
// host and install sub-directory — which the controller computes from the
// request host (`scheme + "://" + host + installDir`, v11 ApiDoc::openapi);
// it becomes servers[0].url.
//
// The "带查询串即 422" guard lives here, not in a separate argument: if baseURL
// carries any query component (e.g. "https://example.test?x=1" or
// "https://example.test/admin/api-doc/openapi?x=1"), Spec returns
// ErrValidationFailed (422) before touching the cache, mirroring
// ApiDoc::openapi's `$this->request->get() !== []` guard. This keeps the
// domain-spec signature `Spec(ctx, baseURL)` (17-open.md §F) both compiling
// and self-defensive: the integrator's controller passes the request URL and
// the query rejection cannot be silently bypassed. A trailing "?" with no
// parameters parses to an empty query and is treated as absent (PHP's
// `get()` returns [] for it).
//
// The doc keeps only the /api/* paths (the 前台原生接口 surface) with the
// components passed through for $ref resolution, and is cached under
// `apidoc:spec:{md5(baseURL)}` for ApiDocCacheTTL. Cache read/write failures
// degrade exactly like Filtered (fresh build; write dropped on read failure).
//
// Scope note: v11 ApiDocSpecService::build additionally folds in
// `docs/contracts/legacy-entrypoints.md` (api.php 旧入口). That is a second
// contract source outside this slice's single-contract scope (17-open.md §A4
// is the openapi.yaml derivation); the legacy-entrypoints surface is left to
// the integrator alongside the route wiring.
func (s *ApiDocSpecService) Spec(ctx context.Context, baseURL string) (map[string]any, error) {
	if hasQueryString(baseURL) {
		return nil, ErrValidationFailed
	}

	key := apiDocCacheKey(baseURL)
	cached, ok, err := s.cache.Get(ctx, key)
	if err != nil {
		// Read failure → treat as miss, direct build, no write-back.
		return s.buildSpec(baseURL)
	}
	if ok {
		return cached, nil
	}

	result, err := s.buildSpec(baseURL)
	if err != nil {
		return nil, err
	}

	_ = s.cache.Put(ctx, key, result, ApiDocCacheTTL)
	return result, nil
}

func (s *ApiDocSpecService) buildSpec(baseURL string) (map[string]any, error) {
	doc, err := parseContract()
	if err != nil {
		return nil, err
	}

	paths := filterAPIPaths(doc)
	return map[string]any{
		"openapi": doc["openapi"],
		"info": map[string]any{
			"title":       "MacCMS v11 API",
			"version":     infoVersion(doc),
			"description": "本站对外接口：/api/* 前台原生接口（单一契约源派生）。",
		},
		"servers":    []any{map[string]any{"url": baseURL, "description": "当前站点"}},
		"tags":       usedTags(doc, paths),
		"paths":      paths,
		"components": doc["components"],
	}, nil
}

// hasQueryString reports whether rawURL carries a query component, mirroring
// v11 ApiDoc::openapi's `$this->request->get() !== []` guard. A raw URL that
// cannot be parsed is treated as carrying a query (a malformed request URL is
// not a clean server origin) → 422. A trailing "?" with no parameters parses
// to an empty RawQuery and is treated as absent ("x=1" → true; "" or "?" →
// false).
func hasQueryString(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return true
	}
	return u.RawQuery != ""
}

// apiDocCacheKey builds the admin API doc cache key for a base URL (v11
// CACHE_PREFIX . md5(baseUrl)).
func apiDocCacheKey(baseURL string) string {
	sum := md5.Sum([]byte(baseURL))
	return ApiDocCachePrefix + hex.EncodeToString(sum[:])
}

// infoVersion extracts the document's info.version (defaulting to the empty
// string, as v11 does when the key is absent).
func infoVersion(doc map[string]any) string {
	info, ok := doc["info"].(map[string]any)
	if !ok {
		return ""
	}
	v, _ := info["version"].(string)
	return v
}
