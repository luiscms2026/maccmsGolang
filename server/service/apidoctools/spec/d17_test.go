package spec

import (
	"context"
	"strings"
	"testing"
)

// TestD17 is the D17 domain acceptance entry for the 「公开 spec 与后台 API
// 文档」 slice (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/apidoctools/spec/... -run '^TestD17$' -count=1 -v`). It
// locks the card assertions from inventory.json#D17.gaps[5] and 17-open.md
// §G6 owned by this slice:
//
//  1. V27306 (GET /openapi/v1/spec): Filtered returns a bare document whose
//     paths key set equals the 6 openapi-v1 paths, with no /admin/* or /api/*;
//  2. V04255 (GET /admin/api-doc/openapi): Spec with no query string computes
//     servers[0].url from the request host and keeps only /api/*; with a query
//     string it returns validation_failed (422).
//
// The granular TestXxx tests cover the individual rules; this entry re-runs
// the real Filtered/Spec services so a `-run '^TestD17$'` run is never empty.
func TestD17(t *testing.T) {
	ctx := context.Background()

	t.Run("G06/public_spec_filtered_paths", func(t *testing.T) {
		doc, err := NewOpenApiSpecService(nil).Filtered(ctx)
		if err != nil {
			t.Fatalf("Filtered() err = %v", err)
		}
		got := pathKeys(doc)
		if len(got) != len(wantExternalPaths) {
			t.Fatalf("paths = %v, want exactly %v", got, wantExternalPaths)
		}
		want := make(map[string]bool, len(wantExternalPaths))
		for _, p := range wantExternalPaths {
			want[p] = true
		}
		for _, p := range got {
			if !want[p] {
				t.Fatalf("unexpected path %q", p)
			}
			if strings.HasPrefix(p, "/admin/") || strings.HasPrefix(p, "/api/") {
				t.Fatalf("leaked internal path %q", p)
			}
		}
	})

	t.Run("G06/admin_api_doc_query_422", func(t *testing.T) {
		// The two-argument Spec(ctx, baseURL) must reject a base URL carrying a
		// query component on its own (no hidden third argument).
		_, err := NewApiDocSpecService(nil).Spec(ctx, "https://aitv91test.1w8k.com?x=1")
		if err == nil {
			t.Fatal("Spec(\"...?x=1\") = nil err, want validation_failed 422")
		}
		if Code(err) != CodeValidationFailed || HTTPStatus(err) != 422 {
			t.Fatalf("Spec(\"...?x=1\") → code=%q status=%d, want validation_failed 422", Code(err), HTTPStatus(err))
		}
	})

	t.Run("G06/admin_api_doc_server_url", func(t *testing.T) {
		doc, err := NewApiDocSpecService(nil).Spec(ctx, "https://aitv91test.1w8k.com")
		if err != nil {
			t.Fatalf("Spec() err = %v", err)
		}
		servers, _ := doc["servers"].([]any)
		if len(servers) != 1 {
			t.Fatalf("servers = %#v, want exactly one", doc["servers"])
		}
		s0, _ := servers[0].(map[string]any)
		if u, _ := s0["url"].(string); u != "https://aitv91test.1w8k.com" {
			t.Fatalf("servers[0].url = %q, want baseURL", u)
		}
		for _, p := range pathKeys(doc) {
			if !strings.HasPrefix(p, "/api/") {
				t.Fatalf("admin doc leaked non-/api path %q", p)
			}
		}
	})
}
