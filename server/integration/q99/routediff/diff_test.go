package routediff

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// managementManifestRows returns the real routes.tsv rows for the D01/D16/D17
// management families — admin accounts (7), config scope (2), schedules (4) and
// open-apps (8) — pulled from DefaultEntries() rather than hand-coded, so the
// positive and negative examples exercise the actual inventory rows (not a
// synthetic lookalike that could drift from routes.tsv).
func managementManifestRows(t *testing.T) []Entry {
	t.Helper()
	entries, err := DefaultEntries()
	if err != nil {
		t.Fatalf("DefaultEntries: %v", err)
	}
	var out []Entry
	for _, e := range entries {
		switch {
		case strings.HasPrefix(e.Path, "/admin/admins"):
			out = append(out, e)
		case e.Path == "/admin/config/:scope":
			out = append(out, e)
		case strings.HasPrefix(e.Path, "/admin/schedules"):
			out = append(out, e)
		case strings.HasPrefix(e.Path, "/admin/open-apps"):
			out = append(out, e)
		}
	}
	if len(out) != 21 {
		t.Fatalf("management manifest rows = %d, want 21 (admins 7 + config 2 + schedules 4 + open-apps 8)", len(out))
	}
	return out
}

// noop is a minimal gin handler for synthetic route registration.
func noop(c *gin.Context) { c.Status(http.StatusNoContent) }

// registerRoutes registers each entry on the gin engine at its real path. The
// management families use only concrete methods and gin-compatible :param
// paths, so they register directly.
func registerRoutes(r *gin.Engine, entries []Entry) {
	for _, e := range entries {
		switch e.Method {
		case "GET":
			r.GET(e.Path, noop)
		case "POST":
			r.POST(e.Path, noop)
		case "PUT":
			r.PUT(e.Path, noop)
		case "DELETE":
			r.DELETE(e.Path, noop)
		case "PATCH":
			r.PATCH(e.Path, noop)
		default: // ANY / RULE / unknown → register the full method set
			r.Any(e.Path, noop)
		}
	}
}

// missingKeys returns the "METHOD /path" keys of a Result.Missing slice.
func missingKeys(ms []Missing) map[string]bool {
	out := make(map[string]bool, len(ms))
	for _, m := range ms {
		out[RouteKey(m.Entry.Method, m.Entry.Path)] = true
	}
	return out
}

// TestQ99 is the Q99 route-difference domain entry. It runs the acceptance
// slices this package owns: the embedded routes.tsv inventory (1089 rows + byte
// fingerprint), the positive example (real manifest rows all hit), the negative
// example (schedules/open-app families reported missing, never silently
// passed), the gin wildcard/RULE compatibility slices, the explicit-disposition
// (排除 + 负例) slice, the gin registration adapter, and the
// unhandled/extra/parser failure modes.
func TestQ99(t *testing.T) {
	t.Run("routes_tsv_parser_reads_1089_rows", testRoutesTsvParser)
	t.Run("transcription_matches_reference_fingerprint", testTranscriptionFingerprint)
	t.Run("parser_rejects_short_rows", testParserRejectsShortRows)
	t.Run("positive_all_registered_hit", testPositiveAllRegistered)
	t.Run("negative_schedules_openapp_reported_missing", testNegativeMissingReported)
	t.Run("relpath_gin_wildcard_compatibility", testRelpathGinWildcardCompatibility)
	t.Run("rule_directive_matches_any_method", testRuleDirectiveMatchesAnyMethod)
	t.Run("rule_directive_reported_missing", testRuleDirectiveReportedMissing)
	t.Run("explicit_disposition_excluded_and_negative", testExplicitDisposition)
	t.Run("gin_routes_adapter", testGinAdapter)
	t.Run("unhandled_unknown_disposition", testUnhandled)
	t.Run("extra_surplus_registration", testExtra)
}

// testRoutesTsvParser reads the embedded routes.tsv transcription and asserts
// the parser yields exactly 1089 entries with the documented 判定 distribution,
// and that the first/last rows are parsed faithfully (域/方法/路径 preserved).
// This is the V-coverage evidence: every inventory row is read, none dropped.
func testRoutesTsvParser(t *testing.T) {
	entries, err := DefaultEntries()
	if err != nil {
		t.Fatalf("DefaultEntries: %v", err)
	}
	if len(entries) != 1089 {
		t.Fatalf("parsed %d routes, want 1089", len(entries))
	}

	counts := map[string]int{}
	for _, e := range entries {
		if e.Method == "" || e.Path == "" || e.Domain == "" {
			t.Fatalf("entry missing mandatory column: %+v", e)
		}
		counts[strings.TrimSpace(e.Disposition)]++
	}
	if counts["核对"] != 1057 || counts["排除旧入口"] != 26 || counts["仅支付边界"] != 6 {
		t.Fatalf("判定 distribution = %v, want 核对=1057 排除旧入口=26 仅支付边界=6", counts)
	}

	first := entries[0]
	if first.Domain != "07" || first.Method != "GET" || first.Path != "/admin/plugin-market" || first.Disposition != "核对" {
		t.Fatalf("first row = %+v, want 07/GET//admin/plugin-market/核对", first)
	}
	last := entries[len(entries)-1]
	if last.Method != "GET" || last.Path != "/series/:id" || last.Disposition != "核对" {
		t.Fatalf("last row = %+v, want GET /series/:id 核对", last)
	}
}

// testTranscriptionFingerprint pins the byte length and sha256 of the embedded
// routesTSV raw string against docs/reference/raw/routes.tsv, so a routes.tsv
// update that is not re-transcribed (or a transcription that mangles content)
// is caught at test time instead of silently drifting.
func testTranscriptionFingerprint(t *testing.T) {
	data := []byte(routesTSV)
	if got := len(data); got != 164798 {
		t.Fatalf("routesTSV byte length = %d, want 164798", got)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != "7ab9a5b1b02008a0d0268ac90538f98282e58093b92082a99ca136f5df61927c" {
		t.Fatalf("routesTSV sha256 = %s, want the reference fingerprint (re-transcribe from docs/reference/raw/routes.tsv)", got)
	}
}

// testParserRejectsShortRows verifies ParseRoutesTSV refuses a data row with
// fewer than the four mandatory columns instead of silently dropping it.
func testParserRejectsShortRows(t *testing.T) {
	in := "域\t应用\t方法\t路径\n" + "02\tadmin\tGET\n"
	_, err := ParseRoutesTSV(strings.NewReader(in))
	if err == nil {
		t.Fatal("ParseRoutesTSV accepted a short row; want error")
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error %q does not name line 2", err)
	}
}

// testPositiveAllRegistered is the 正例: every real management manifest row is
// registered on a gin engine, so the diff reports all matched, no missing, no
// extra, and both Clean and Complete hold.
func testPositiveAllRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	entries := managementManifestRows(t)
	registerRoutes(r, entries)

	res := Check(entries, FromGin(r.Routes()), nil)
	if !res.Clean() {
		t.Fatalf("positive example not clean: %s\nmissing=%v\nextra=%v", res.String(), res.Missing, res.Extra)
	}
	if !res.Complete() {
		t.Fatalf("positive example incomplete: %s", res.String())
	}
	if res.Matched != len(entries) {
		t.Fatalf("Matched = %d, want %d", res.Matched, len(entries))
	}
}

// testNegativeMissingReported is the 反例: only the admin/config families are
// registered; the schedules and open-app families are omitted and must be
// reported as missing rather than silently passed.
func testNegativeMissingReported(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	entries := managementManifestRows(t)
	for _, e := range entries {
		if strings.HasPrefix(e.Path, "/admin/schedules") || strings.HasPrefix(e.Path, "/admin/open-apps") {
			continue // deliberately omit the schedules and open-app groups
		}
		registerRoutes(r, []Entry{e})
	}

	res := Check(entries, FromGin(r.Routes()), nil)
	if res.Clean() {
		t.Fatal("negative example reported clean; missing routes were silently passed")
	}
	if res.Complete() {
		t.Fatal("negative example reported complete; unexpected gaps were not surfaced")
	}

	keys := missingKeys(res.Missing)
	wantMissing := []string{
		"GET /admin/schedules",
		"POST /admin/schedules/:key/run",
		"GET /admin/schedules/:key/runs",
		"PUT /admin/schedules/:key/enabled",
		"GET /admin/open-apps",
		"POST /admin/open-apps",
		"GET /admin/open-apps/:id",
		"PUT /admin/open-apps/:id",
		"DELETE /admin/open-apps/:id",
		"POST /admin/open-apps/:id/reset-secret",
		"PUT /admin/open-apps/:id/status",
		"GET /admin/open-apps/:id/usage",
	}
	for _, k := range wantMissing {
		if !keys[k] {
			t.Fatalf("route %s not reported missing; got %v", k, keys)
		}
	}
	if len(res.Missing) != len(wantMissing) {
		t.Fatalf("Missing = %d entries, want %d (%v)", len(res.Missing), len(wantMissing), keys)
	}
}

// testRelpathGinWildcardCompatibility locks the P1 fix for the gin catch-all:
// the inventory's "<relpath>" (routes.tsv 417–419) must match the actual
// "templates/:dir/files/*relpath" registration instead of being misreported as
// missing+extra.
func testRelpathGinWildcardCompatibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/templates/:dir/files/*relpath", noop)
	r.PUT("/admin/templates/:dir/files/*relpath", noop)
	r.DELETE("/admin/templates/:dir/files/*relpath", noop)

	entries, err := DefaultEntries()
	if err != nil {
		t.Fatalf("DefaultEntries: %v", err)
	}
	var rel []Entry
	for _, e := range entries {
		if e.Path == "/admin/templates/:dir/files/<relpath>" {
			rel = append(rel, e)
		}
	}
	if len(rel) != 3 {
		t.Fatalf("relpath manifest rows = %d, want 3", len(rel))
	}

	res := Check(rel, FromGin(r.Routes()), nil)
	if !res.Clean() {
		t.Fatalf("relpath wildcard diff not clean: %s\nmissing=%v\nextra=%v", res.String(), res.Missing, res.Extra)
	}
	if res.Matched != 3 {
		t.Fatalf("Matched = %d, want 3", res.Matched)
	}
}

// testRuleDirectiveMatchesAnyMethod locks the P1 fix for the RULE directive:
// "RULE /api/update/wake" is method-agnostic, so registering GET/POST on the
// path must match (no missing) and must not produce extra GET/POST entries.
func testRuleDirectiveMatchesAnyMethod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/update/wake", noop)
	r.POST("/api/update/wake", noop)

	entries := []Entry{{Method: "RULE", Path: "/api/update/wake", Disposition: "核对"}}
	res := Check(entries, FromGin(r.Routes()), nil)
	if !res.Clean() {
		t.Fatalf("RULE directive diff not clean: %s\nmissing=%v\nextra=%v", res.String(), res.Missing, res.Extra)
	}
	if res.Matched != 1 {
		t.Fatalf("Matched = %d, want 1", res.Matched)
	}
}

// testRuleDirectiveReportedMissing is the inverse regression: a RULE route with
// no registration on its path must be reported missing (never silently passed).
func testRuleDirectiveReportedMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New() // nothing registered on /api/update/wake

	entries := []Entry{{Method: "RULE", Path: "/api/update/wake", Disposition: "核对"}}
	res := Check(entries, FromGin(r.Routes()), nil)
	if res.Clean() {
		t.Fatal("RULE directive reported clean despite no registration")
	}
	if len(res.Missing) != 1 || res.Missing[0].Entry.Method != "RULE" || res.Missing[0].Entry.Path != "/api/update/wake" {
		t.Fatalf("Missing = %+v, want the single RULE /api/update/wake entry", res.Missing)
	}
}

// testExplicitDisposition verifies the 排除 and 负例 halves of the invariant:
// an excluded route (排除旧入口/仅支付边界) that is not mounted is not missing,
// and a negative example that is not mounted is reported in Missing with
// Negative=true while still leaving the result Complete (it is disposed).
func testExplicitDisposition(t *testing.T) {
	entries := []Entry{
		{Method: "GET", Path: "/admin/keep", Disposition: "核对"},
		{Method: "GET", Path: "/index.php/user/reg", Disposition: "排除旧入口"},
		{Method: "GET", Path: "/api/trade/pay-config", Disposition: "仅支付边界"},
		{Method: "GET", Path: "/admin/known-gap", Disposition: "核对"},
	}
	actual := []Registered{
		{Method: "GET", Path: "/admin/keep"},
	}

	res := Check(entries, actual, map[string]bool{RouteKey("GET", "/admin/known-gap"): true})

	if !res.Complete() {
		t.Fatalf("explicit disposition incomplete: %s (unhandled=%v unexpected=%v)", res.String(), res.Unhandled, res.UnexpectedGaps())
	}
	if res.Clean() {
		t.Fatal("explicit disposition reported clean despite a recorded negative example gap")
	}
	if res.Excluded != 2 {
		t.Fatalf("Excluded = %d, want 2", res.Excluded)
	}
	if res.Matched != 1 {
		t.Fatalf("Matched = %d, want 1", res.Matched)
	}
	if len(res.Missing) != 1 || !res.Missing[0].Negative || res.Missing[0].Entry.Path != "/admin/known-gap" {
		t.Fatalf("Missing = %+v, want the single negative example /admin/known-gap", res.Missing)
	}
	if len(res.UnexpectedGaps()) != 0 {
		t.Fatalf("UnexpectedGaps = %+v, want none (negative examples are disposed)", res.UnexpectedGaps())
	}
}

// testGinAdapter verifies FromGin converts a real gin route table into the
// checker's Registered shape, so a whole-site run can feed engine.Routes()
// directly. It also exercises an ANY registration matching an ANY expected row.
func testGinAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/admins", noop)
	r.Any("/api/echo", noop)

	actual := FromGin(r.Routes())
	if len(actual) == 0 {
		t.Fatal("FromGin produced no routes")
	}

	entries := []Entry{
		{Method: "GET", Path: "/admin/admins", Disposition: "核对"},
		{Method: "ANY", Path: "/api/echo", Disposition: "核对"},
	}
	res := Check(entries, actual, nil)
	if !res.Clean() {
		t.Fatalf("gin adapter diff not clean: %s\nextra=%v\nmissing=%v", res.String(), res.Extra, res.Missing)
	}
	if res.Matched != 2 {
		t.Fatalf("Matched = %d, want 2", res.Matched)
	}
}

// testUnhandled verifies that an expected route with an unrecognized 判定 and
// no mount is reported as 未处置 and breaks Complete — no silent fall-through.
func testUnhandled(t *testing.T) {
	entries := []Entry{
		{Method: "GET", Path: "/admin/keep", Disposition: "核对"},
		{Method: "GET", Path: "/admin/mystery", Disposition: ""},
	}
	actual := []Registered{{Method: "GET", Path: "/admin/keep"}}

	res := Check(entries, actual, nil)
	if res.Complete() {
		t.Fatal("unhandled route reported complete")
	}
	if len(res.Unhandled) != 1 || res.Unhandled[0].Path != "/admin/mystery" {
		t.Fatalf("Unhandled = %+v, want /admin/mystery", res.Unhandled)
	}
	if len(res.Missing) != 0 {
		t.Fatalf("Missing = %+v, want none (unhandled is its own category)", res.Missing)
	}
}

// testExtra verifies that an actually-registered route absent from the expected
// inventory is reported as 多余. It also documents the Complete/Clean split:
// an extra route breaks Clean (strict) but not Complete (which concerns only
// the expected inventory).
func testExtra(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/admin/kept", noop)
	r.GET("/admin/surplus", noop)

	entries := []Entry{{Method: "GET", Path: "/admin/kept", Disposition: "核对"}}
	res := Check(entries, FromGin(r.Routes()), nil)

	if res.Clean() {
		t.Fatal("extra route reported clean")
	}
	if len(res.Extra) != 1 || res.Extra[0].Path != "/admin/surplus" {
		t.Fatalf("Extra = %+v, want /admin/surplus", res.Extra)
	}
	// Complete concerns only the expected inventory: the kept route is mounted,
	// so there are no unexpected gaps even though an extra route exists. The
	// strict all-matched check is Clean, which does fail above.
	if !res.Complete() {
		t.Fatalf("Complete = false for an extra-only diff; extra routes are not an expected-inventory gap: %s", res.String())
	}
}
