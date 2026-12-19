package spec

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// wantExternalPaths is the frozen openapi-v1 surface (reference/raw/openapi.tsv
// 27258,27306,27341,27413,27468,27571). Filtered must return exactly this set
// of path keys — no more, no fewer.
var wantExternalPaths = []string{
	"/openapi/v1/ping",
	"/openapi/v1/spec",
	"/openapi/v1/content/{type}",
	"/openapi/v1/content/{type}/{id}",
	"/openapi/v1/provide/{type}",
	"/openapi/v1/ingest/{type}",
}

// The embedded snapshot is a derived subset of v11 docs/contracts/openapi.yaml
// (src sha256 62192d98…, 696 paths). These counts freeze that derivation; if
// the reference version changes, the re-embed must update them (AGENTS.md
// 「参考版本变化先记录差异」) — they are not implementation constants. The
// subset keeps every /openapi/v1/* and /api/* path verbatim (so Filtered and
// Spec each derive their full v11 surface) plus six domain-17 /admin/* paths so
// the "no /admin/*" negative assertion is non-vacuous.
const (
	contractPathCount       = 226 // 6 /openapi/v1/* + 214 /api/* + 6 /admin/*
	contractAdminPathCount  = 6   // /admin/open-apps* + /admin/api-doc/openapi
	contractAPIPathCount    = 214 // /api/*
	contractExternalPathCnt = 6   // /openapi/v1/* (openapi-v1 tagged)
)

func pathKeys(doc map[string]any) []string {
	raw, _ := doc["paths"].(map[string]any)
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	return keys
}

func countPathsByPrefix(doc map[string]any, prefix string) int {
	n := 0
	for _, p := range pathKeys(doc) {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

// TestEmbeddedContractShape locks the fidelity of the embedded single source:
// it must carry the full openapi-v1 (6) and /api/* (214) surfaces plus a real
// /admin/* surface (6), so the negative assertions below are non-vacuous and
// the openapi-v1 paths carry their full v11 definitions
// (description/parameters/responses/$ref) rather than hand-written placeholders.
func TestEmbeddedContractShape(t *testing.T) {
	doc, err := parseContract()
	if err != nil {
		t.Fatalf("parseContract() err = %v", err)
	}

	if got := len(pathKeys(doc)); got != contractPathCount {
		t.Fatalf("embedded contract path count = %d, want %d", got, contractPathCount)
	}
	if got := countPathsByPrefix(doc, "/admin/"); got != contractAdminPathCount {
		t.Fatalf("embedded contract /admin/* count = %d, want %d", got, contractAdminPathCount)
	}
	if got := countPathsByPrefix(doc, "/api/"); got != contractAPIPathCount {
		t.Fatalf("embedded contract /api/* count = %d, want %d", got, contractAPIPathCount)
	}
	if got := countPathsByPrefix(doc, "/openapi/"); got != contractExternalPathCnt {
		t.Fatalf("embedded contract /openapi/* count = %d, want %d", got, contractExternalPathCnt)
	}

	// The 6 openapi-v1 paths must carry their full v11 definitions: every
	// operation has a non-empty description and a responses map — not the
	// minimal placeholders of a hand-written stub. /openapi/v1/spec is a
	// no-auth, no-parameter endpoint, so `parameters` is asserted only where
	// v11 defines it (the 5 signing/reading/writing paths), via the `$ref`
	// entries into #/components/parameters.
	hasRefParams := false
	for _, p := range wantExternalPaths {
		item, ok := doc["paths"].(map[string]any)[p].(map[string]any)
		if !ok || len(item) == 0 {
			t.Fatalf("embedded contract path %q missing/empty", p)
		}
		for _, op := range item {
			opMap, ok := op.(map[string]any)
			if !ok {
				continue
			}
			if d, _ := opMap["description"].(string); strings.TrimSpace(d) == "" {
				t.Fatalf("embedded contract path %q has an operation with no description", p)
			}
			if responses, ok := opMap["responses"].(map[string]any); !ok || len(responses) == 0 {
				t.Fatalf("embedded contract path %q has an operation with no responses", p)
			}
			params, _ := opMap["parameters"].([]any)
			for _, param := range params {
				pm, ok := param.(map[string]any)
				if !ok {
					continue
				}
				if ref, ok := pm["$ref"].(string); ok && strings.HasPrefix(ref, "#/components/parameters/") {
					hasRefParams = true
				}
			}
		}
	}
	if !hasRefParams {
		t.Fatalf("embedded contract openapi-v1 paths have no $ref parameters (stub would lack them)")
	}

	if _, ok := doc["components"].(map[string]any); !ok {
		t.Fatalf("embedded contract has no components (would dangle $refs)")
	}
}

func TestFilteredPathsExactlyExternalSet(t *testing.T) {
	svc := NewOpenApiSpecService(nil)
	doc, err := svc.Filtered(context.Background())
	if err != nil {
		t.Fatalf("Filtered() err = %v", err)
	}

	got := pathKeys(doc)
	if len(got) != len(wantExternalPaths) {
		t.Fatalf("Filtered() path count = %d, want %d (got %v)", len(got), len(wantExternalPaths), got)
	}
	want := make(map[string]bool, len(wantExternalPaths))
	for _, p := range wantExternalPaths {
		want[p] = true
	}
	for _, p := range got {
		if !want[p] {
			t.Fatalf("Filtered() returned unexpected path %q", p)
		}
	}
}

// TestFilteredPathsCarryFullContent proves Filtered preserves the source path
// items verbatim (v11 keeps a matching path whole, no operation pruning): each
// returned openapi-v1 path still carries its description/parameters/responses,
// i.e. Filtered is a true derivation, not a placeholder substitution.
func TestFilteredPathsCarryFullContent(t *testing.T) {
	doc, err := NewOpenApiSpecService(nil).Filtered(context.Background())
	if err != nil {
		t.Fatalf("Filtered() err = %v", err)
	}
	paths := doc["paths"].(map[string]any)
	for _, p := range wantExternalPaths {
		item, ok := paths[p].(map[string]any)
		if !ok || len(item) == 0 {
			t.Fatalf("Filtered() path %q missing/empty", p)
		}
		for _, op := range item {
			opMap, ok := op.(map[string]any)
			if !ok {
				continue
			}
			if _, ok := opMap["description"]; !ok {
				t.Fatalf("Filtered() path %q lost its description", p)
			}
			if _, ok := opMap["responses"]; !ok {
				t.Fatalf("Filtered() path %q lost its responses", p)
			}
		}
	}
}

func TestFilteredExcludesAdminAndAPIPaths(t *testing.T) {
	// The embedded source must actually contain /admin/* and /api/* paths,
	// otherwise the negative assertion is vacuous (防空跑). It has 6 /admin/*
	// and 214 /api/* paths (asserted separately in TestEmbeddedContractShape).
	src, err := parseContract()
	if err != nil {
		t.Fatalf("parseContract() err = %v", err)
	}
	if !hasAnyPrefix(pathKeys(src), "/admin/") {
		t.Fatalf("embedded contract has no /admin/* path; negative test would be vacuous")
	}
	if !hasAnyPrefix(pathKeys(src), "/api/") {
		t.Fatalf("embedded contract has no /api/* path; negative test would be vacuous")
	}

	svc := NewOpenApiSpecService(nil)
	doc, err := svc.Filtered(context.Background())
	if err != nil {
		t.Fatalf("Filtered() err = %v", err)
	}
	for _, p := range pathKeys(doc) {
		if strings.HasPrefix(p, "/admin/") {
			t.Fatalf("Filtered() leaked admin path %q", p)
		}
		if strings.HasPrefix(p, "/api/") {
			t.Fatalf("Filtered() leaked api path %q", p)
		}
	}
}

func TestFilteredPassthroughSections(t *testing.T) {
	svc := NewOpenApiSpecService(nil)
	doc, err := svc.Filtered(context.Background())
	if err != nil {
		t.Fatalf("Filtered() err = %v", err)
	}
	for _, k := range []string{"openapi", "info", "servers", "components"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("Filtered() missing passthrough section %q", k)
		}
	}
	if v, _ := doc["openapi"].(string); v != "3.1.0" {
		t.Fatalf("Filtered() openapi = %q, want 3.1.0", v)
	}
}

func TestFilteredCacheHitAvoidsReparse(t *testing.T) {
	c := NewMemoryCache()
	svc := NewOpenApiSpecService(c)

	if _, err := svc.Filtered(context.Background()); err != nil {
		t.Fatalf("first Filtered() err = %v", err)
	}
	if c.Len() != 1 {
		t.Fatalf("cache Len after first Filtered = %d, want 1 (write-back on miss)", c.Len())
	}

	second, err := svc.Filtered(context.Background())
	if err != nil {
		t.Fatalf("second Filtered() err = %v", err)
	}
	if got := pathKeys(second); len(got) != len(wantExternalPaths) {
		t.Fatalf("cached Filtered() path count = %d, want %d", len(got), len(wantExternalPaths))
	}
	if c.Len() != 1 {
		t.Fatalf("cache Len after second Filtered = %d, want 1 (no duplicate write)", c.Len())
	}
}

// failingCache simulates a down Valkey: Get always errors, Put records calls
// so tests can assert "read failure → no write-back".
type failingCache struct {
	puts int
}

func (f *failingCache) Get(context.Context, string) (map[string]any, bool, error) {
	return nil, false, errors.New("valkey: connection refused")
}

func (f *failingCache) Put(context.Context, string, map[string]any, time.Duration) error {
	f.puts++
	return errors.New("valkey: connection refused")
}

func TestFilteredReadFailureNoWriteback(t *testing.T) {
	f := &failingCache{}
	svc := NewOpenApiSpecService(f)

	doc, err := svc.Filtered(context.Background())
	if err != nil {
		t.Fatalf("Filtered() with down cache err = %v, want nil (degrade to parse)", err)
	}
	if got := pathKeys(doc); len(got) != len(wantExternalPaths) {
		t.Fatalf("Filtered() with down cache path count = %d, want %d", len(got), len(wantExternalPaths))
	}
	if f.puts != 0 {
		t.Fatalf("Filtered() with down cache Put called %d times, want 0 (no write-back on read failure)", f.puts)
	}
}

func TestSpecServerURLAndAPISubset(t *testing.T) {
	svc := NewApiDocSpecService(nil)
	doc, err := svc.Spec(context.Background(), "https://aitv91test.1w8k.com")
	if err != nil {
		t.Fatalf("Spec() err = %v", err)
	}

	servers, ok := doc["servers"].([]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("Spec() servers = %#v, want exactly one", doc["servers"])
	}
	s0, _ := servers[0].(map[string]any)
	if u, _ := s0["url"].(string); u != "https://aitv91test.1w8k.com" {
		t.Fatalf("Spec() servers[0].url = %q, want baseURL", u)
	}

	// The admin doc keeps only /api/* (前台原生接口), never /openapi/* or /admin/*.
	// The embedded source has 214 /api/* paths; all of them must be present.
	got := pathKeys(doc)
	if len(got) != contractAPIPathCount {
		t.Fatalf("Spec() path count = %d, want %d /api/* paths", len(got), contractAPIPathCount)
	}
	for _, p := range got {
		if !strings.HasPrefix(p, "/api/") {
			t.Fatalf("Spec() returned non-/api path %q", p)
		}
	}
}

// TestSpecQueryStringReturnsValidationFailed locks the P1 fix: the two-argument
// domain signature Spec(ctx, baseURL) must reject a base URL that carries a
// query component. This is exactly the call shape an integrator controller
// derives from 17-open.md §F — the query rejection must not require a hidden
// third argument.
func TestSpecQueryStringReturnsValidationFailed(t *testing.T) {
	svc := NewApiDocSpecService(nil)
	for _, u := range []string{
		"https://aitv91test.1w8k.com?x=1",
		"https://aitv91test.1w8k.com?x=1&y=2",
		"https://aitv91test.1w8k.com/admin/api-doc/openapi?x=1",
	} {
		_, err := svc.Spec(context.Background(), u)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Spec(%q) err = %v, want ErrValidationFailed", u, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Spec(%q) Code(err) = %q, want %q", u, Code(err), CodeValidationFailed)
		}
		if HTTPStatus(err) != 422 {
			t.Fatalf("Spec(%q) HTTPStatus(err) = %d, want 422", u, HTTPStatus(err))
		}
	}
}

func TestSpecEmptyQueryStringOK(t *testing.T) {
	svc := NewApiDocSpecService(nil)
	// No query, and a trailing "?" with no parameters, are both absent
	// (v11 `get()` returns [] for them) → not a validation failure.
	for _, u := range []string{
		"https://aitv91test.1w8k.com",
		"https://aitv91test.1w8k.com?",
	} {
		if _, err := svc.Spec(context.Background(), u); err != nil {
			t.Fatalf("Spec(%q) err = %v, want nil (no params)", u, err)
		}
	}
}

func TestSpecCacheKeyIsolationByBaseURL(t *testing.T) {
	c := NewMemoryCache()
	svc := NewApiDocSpecService(c)

	for _, u := range []string{"https://a.example.com", "https://b.example.com"} {
		if _, err := svc.Spec(context.Background(), u); err != nil {
			t.Fatalf("Spec(%q) err = %v", u, err)
		}
	}
	if c.Len() != 2 {
		t.Fatalf("cache Len = %d, want 2 (isolated per base URL)", c.Len())
	}
}

func TestSpecReadFailureNoWriteback(t *testing.T) {
	f := &failingCache{}
	svc := NewApiDocSpecService(f)

	doc, err := svc.Spec(context.Background(), "https://a.example.com")
	if err != nil {
		t.Fatalf("Spec() with down cache err = %v, want nil", err)
	}
	servers, _ := doc["servers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("Spec() with down cache servers = %#v, want exactly one", doc["servers"])
	}
	if f.puts != 0 {
		t.Fatalf("Spec() with down cache Put called %d times, want 0", f.puts)
	}
}

func hasAnyPrefix(paths []string, prefix string) bool {
	for _, p := range paths {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}
