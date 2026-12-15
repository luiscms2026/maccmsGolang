// Package t52_test is the wave-6 cross-package verification slice for the
// read-only pure-logic module service/collect/sourcecheck (D10 「资源目录来源
// 资格判断」). It imports sourcecheck from an external package — exactly as the
// eventual POST /admin/resource-center/check HTTP adapter will — and drives
// Resolve with realistic synthetic catalogs that mirror the three v11 source
// sets in ResourceHubService::resolveKnownUrl:
//
//   - collect  : Db::name('collect')->where('url', $url)->find()
//   - custom   : ResourceHubService::customSites() (ext_provider rows with a
//     non-empty url)
//   - cloud    : ResourceHubCatalogService::fetchSites()['sites']
//
// It does NOT re-implement Resolve's rule table (that lives in sourcecheck and
// is covered by its own unit tests); it verifies the contract an external
// caller relies on: the G05 whitelist rejection and its machine code, the fixed
// three-tier precedence over a realistic multi-entry catalog, the
// cloud-carries-no-auth invariant, input non-mutation, and the zero-value
// Context returned alongside the rejection.
//
// All data is synthetic. No database, network, cache or external service is
// touched — matching the module's "纯逻辑不发网络请求" contract.
//
// 待联调 (pending wiring, not built yet and therefore not exercised here):
//
//   - The three []sourcecheck.Entry sets are materialized by the caller from
//     collect rows / ext_provider.conf JSON / the cloud catalog; the DB and
//     catalog client adapters are not built, so the fixtures below hand
//     already-materialized entries using the documented row→Entry mapping.
//   - The HTTP adapter (controller input validation url non-empty <=255,
//     requestedType in {1,2}, and mapping ErrUnknownURL → 422
//     resource_hub_unknown_url) is not built; this slice asserts only the
//     logic contract it will consume.
package t52_test

import (
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
)

// catalog is a realistic three-tier fixture set, mirroring the three v11 source
// sets after the caller has materialized them into []sourcecheck.Entry. Several
// URLs deliberately appear in more than one set so the fixed precedence
// (collect → custom → cloud) is observable from outside the package.
func catalog() (collect, custom, cloud []sourcecheck.Entry) {
	collect = []sourcecheck.Entry{
		{URL: "http://collect-a.example/api", Type: 1, AppID: "c-a-id", AppKey: "c-a-key", Param: "ac=list"},
		{URL: "http://shared.example/api", Type: 1, AppID: "c-shared-id", AppKey: "c-shared-key", Param: "ct=1"},
		{URL: "http://collect-b.example/api", Type: 2, AppID: "c-b-id", AppKey: "c-b-key", Param: ""},
	}
	custom = []sourcecheck.Entry{
		{URL: "http://custom-x.example/api", Type: 2, AppID: "x-id", AppKey: "x-key", Param: "mid=1"},
		{URL: "http://shared.example/api", Type: 2, AppID: "x-shared-id", AppKey: "x-shared-key", Param: ""},
		{URL: "http://custom-default.example/api", Type: 1, AppID: "", AppKey: "", Param: ""},
	}
	cloud = []sourcecheck.Entry{
		{URL: "http://cloud-json.example/", Type: 1},
		{URL: "http://shared.example/api", Type: 1},
		{URL: "http://cloud-xml.example/", Type: 2},
		{URL: "http://cloud-untyped.example/", Type: 0},
	}
	return collect, custom, cloud
}

// TestD10 is the D10 domain entry for this integration slice. It runs the G05
// 「资源中心 URL 白名单」 acceptance at the logic boundary the HTTP adapter
// will sit on top of.
func TestD10(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("unknown_url_rejected_with_machine_code", testUnknownURLRejected)
		t.Run("collect_wins_over_custom_and_cloud", testCollectWins)
		t.Run("custom_wins_over_cloud", testCustomWinsOverCloud)
		t.Run("cloud_match_never_leaks_auth", testCloudNeverLeaksAuth)
		t.Run("cloud_registered_type_overrides_requested", testCloudRegisteredTypeOverridesRequested)
		t.Run("cloud_untyped_falls_back_to_requested", testCloudUntypedFallsBack)
		t.Run("exact_match_no_normalization", testExactMatch)
		t.Run("catalog_is_not_mutated", testCatalogNotMutated)
		t.Run("rejection_returns_zero_context", testRejectionZeroContext)
	})
}

// testUnknownURLRejected is the G05 whitelist hard constraint as seen by an
// external caller: a URL in none of the three sets must be rejected, the error
// must be detectable with errors.Is across the package boundary, and Code must
// yield the exact v11 machine code the HTTP layer maps to 422.
func testUnknownURLRejected(t *testing.T) {
	collect, custom, cloud := catalog()

	_, err := sourcecheck.Resolve("http://nowhere.example/api", 1, collect, custom, cloud)
	if err == nil {
		t.Fatal("Resolve(unknown) err = nil, want ErrUnknownURL")
	}
	if !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("errors.Is(err, ErrUnknownURL) = false, err = %v", err)
	}
	if got := sourcecheck.Code(err); got != sourcecheck.CodeUnknownURL {
		t.Fatalf("Code(err) = %q, want %q", got, sourcecheck.CodeUnknownURL)
	}
	if sourcecheck.CodeUnknownURL != "resource_hub_unknown_url" {
		t.Fatalf("CodeUnknownURL = %q, want the v11 machine code", sourcecheck.CodeUnknownURL)
	}
}

// testCollectWins verifies the first tier of the fixed precedence over a
// realistic catalog: a URL present in collect, custom and cloud resolves to the
// collect row's own auth material and type.
func testCollectWins(t *testing.T) {
	collect, custom, cloud := catalog()

	got, err := sourcecheck.Resolve("http://shared.example/api", 1, collect, custom, cloud)
	if err != nil {
		t.Fatalf("Resolve(shared) err = %v, want nil", err)
	}
	want := sourcecheck.Context{Type: 1, AppID: "c-shared-id", AppKey: "c-shared-key", Param: "ct=1"}
	if got != want {
		t.Fatalf("Resolve(shared) = %+v, want %+v", got, want)
	}
}

// testCustomWinsOverCloud verifies the second tier: a URL in custom and cloud
// but not collect resolves to the custom row, carrying its auth material.
func testCustomWinsOverCloud(t *testing.T) {
	_, custom, cloud := catalog()

	got, err := sourcecheck.Resolve("http://custom-x.example/api", 1, nil, custom, cloud)
	if err != nil {
		t.Fatalf("Resolve(custom-x) err = %v, want nil", err)
	}
	want := sourcecheck.Context{Type: 2, AppID: "x-id", AppKey: "x-key", Param: "mid=1"}
	if got != want {
		t.Fatalf("Resolve(custom-x) = %+v, want %+v", got, want)
	}
}

// testCloudNeverLeaksAuth verifies the security invariant of the third tier: a
// cloud-catalog match always resolves to empty AppID/AppKey/Param regardless of
// requestedType or the registered type, because the catalog is a public address
// with no outbound auth.
func testCloudNeverLeaksAuth(t *testing.T) {
	_, _, cloud := catalog()

	for _, tc := range []struct {
		url  string
		typ  int
		want int
	}{
		{url: "http://cloud-json.example/", typ: 1, want: 1},
		{url: "http://cloud-xml.example/", typ: 1, want: 2},
	} {
		got, err := sourcecheck.Resolve(tc.url, tc.typ, nil, nil, cloud)
		if err != nil {
			t.Fatalf("Resolve(%q) err = %v, want nil", tc.url, err)
		}
		if got.Type != tc.want {
			t.Fatalf("Resolve(%q) type = %d, want %d", tc.url, got.Type, tc.want)
		}
		if got.AppID != "" || got.AppKey != "" || got.Param != "" {
			t.Fatalf("Resolve(%q) leaked auth: %+v", tc.url, got)
		}
	}
}

// testCloudRegisteredTypeOverridesRequested verifies that a cloud entry with a
// registered type wins over the caller's requestedType.
func testCloudRegisteredTypeOverridesRequested(t *testing.T) {
	_, _, cloud := catalog()

	got, err := sourcecheck.Resolve("http://cloud-xml.example/", 1, nil, nil, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if got.Type != 2 {
		t.Fatalf("Resolve type = %d, want registered 2 over requested 1", got.Type)
	}
}

// testCloudUntypedFallsBack verifies that a cloud entry with Type==0 (the
// documented "not registered" marker) falls back to the caller's requestedType
// and still carries no auth.
func testCloudUntypedFallsBack(t *testing.T) {
	_, _, cloud := catalog()

	got, err := sourcecheck.Resolve("http://cloud-untyped.example/", 2, nil, nil, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	want := sourcecheck.Context{Type: 2}
	if got != want {
		t.Fatalf("Resolve = %+v, want %+v", got, want)
	}
}

// testExactMatch verifies the exact-match contract at the integration boundary:
// a trailing-slash or case variant of a known URL is a different URL and is
// rejected, never silently normalized (v11 compares with === on the raw URL).
func testExactMatch(t *testing.T) {
	collect, custom, cloud := catalog()

	// "http://cloud-json.example/" is registered with the trailing slash; the
	// slash-less form must NOT resolve.
	if _, err := sourcecheck.Resolve("http://cloud-json.example", 1, collect, custom, cloud); !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("Resolve(slash-less) err = %v, want ErrUnknownURL (exact match only)", err)
	}
	// A case change on a collect URL must not resolve.
	if _, err := sourcecheck.Resolve("HTTP://COLLECT-A.EXAMPLE/api", 1, collect, custom, cloud); !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("Resolve(upper-case) err = %v, want ErrUnknownURL (exact match only)", err)
	}
}

// testCatalogNotMutated verifies Resolve treats the caller's entry slices as
// read-only: after resolving against the shared catalog the fixtures are
// bit-for-bit unchanged, so the same catalog can be reused across requests.
func testCatalogNotMutated(t *testing.T) {
	collect, custom, cloud := catalog()
	collectOrig, customOrig, cloudOrig := cloneEntries(collect), cloneEntries(custom), cloneEntries(cloud)

	if _, err := sourcecheck.Resolve("http://shared.example/api", 1, collect, custom, cloud); err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if _, err := sourcecheck.Resolve("http://cloud-json.example/", 1, collect, custom, cloud); err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if _, err := sourcecheck.Resolve("http://nowhere.example/api", 1, collect, custom, cloud); !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("Resolve err = %v, want ErrUnknownURL", err)
	}

	if !equalEntries(collect, collectOrig) {
		t.Fatalf("collect mutated:\n got %+v\nwant %+v", collect, collectOrig)
	}
	if !equalEntries(custom, customOrig) {
		t.Fatalf("custom mutated:\n got %+v\nwant %+v", custom, customOrig)
	}
	if !equalEntries(cloud, cloudOrig) {
		t.Fatalf("cloud mutated:\n got %+v\nwant %+v", cloud, cloudOrig)
	}
}

// testRejectionZeroContext verifies that when the URL is rejected the returned
// Context is the zero value — the caller must never receive a partially filled
// connection context alongside the error.
func testRejectionZeroContext(t *testing.T) {
	collect, custom, cloud := catalog()

	got, err := sourcecheck.Resolve("http://nowhere.example/api", 1, collect, custom, cloud)
	if !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("err = %v, want ErrUnknownURL", err)
	}
	if got != (sourcecheck.Context{}) {
		t.Fatalf("rejection returned non-zero Context %+v", got)
	}
}

func cloneEntries(in []sourcecheck.Entry) []sourcecheck.Entry {
	out := make([]sourcecheck.Entry, len(in))
	copy(out, in)
	return out
}

func equalEntries(a, b []sourcecheck.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
