package cacheping

import "testing"

// TestD16 is the D16 domain entry for the cache-ping HTTP adapter slice
// (V35009). It aggregates the acceptance assertions under the project's domain
// test name so `go test -run '^TestD16$'` runs real cases (no zero-test pass):
// the positive connectivity report (config.update / config_scope.site / "*")
// plus the permission (403), identity (401) and missing-dependency
// (no fake success) counter-examples.
func TestD16(t *testing.T) {
	t.Run("V35009", testV35009)
}

// testV35009 covers trace V35009: POST /admin/system/cache-ping with
// config.update|config_scope.site (OR semantics), response statuses 200/401/
// 403, and the explicit-failure rule when Valkey is missing.
func testV35009(t *testing.T) {
	t.Run("success_with_config_update", TestCachePingSuccessReturnsOK)
	t.Run("success_with_config_scope_site", TestCachePingScopePointAllows)
	t.Run("success_with_wildcard", TestCachePingWildcardAllows)
	t.Run("no_permission_403", TestCachePingNoPermission403)
	t.Run("nil_authorizer_default_deny_403", TestCachePingNilAuthorizerDefaultDeny403)
	t.Run("deny_precedes_ping", TestCachePingDenyPrecedesPing)
	t.Run("valkey_down_ok_false", TestCachePingValkeyDownReturnsOKFalse)
	t.Run("valkey_missing_ok_false", TestCachePingValkeyMissingReturnsOKFalse)
	t.Run("nil_pinger_500", TestCachePingNilPingerReturns500)
	t.Run("no_token_401", TestCachePingNoToken401)
}
