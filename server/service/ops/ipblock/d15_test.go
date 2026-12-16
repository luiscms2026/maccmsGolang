package ipblock

import "testing"

// TestD15 is the domain-15 entry for this slice. It groups the v11 IP-block
// acceptance (cases.tsv TestD15/G05, 15-ops.md:107) under a stable sub-test
// name so `go test -run '^TestD15$'` selects the cases instead of silently
// matching zero tests. The G05 sub-cases cover: fail-open when Valkey is down
// (an active block must not turn a normal write request into a rejection);
// expired/revoked blocks do not block; the permanent sentinel compares
// correctly; the management list is read-only; revoke is idempotent.
func TestD15(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("ipblock_active_block_valkey_down_fail_open", TestIsBlockedFailOpenValkeyDown)
		t.Run("ipblock_mid_scan_valkey_failure_fail_open", TestIsBlockedFailOpenMidScanGet)
		t.Run("ipblock_expired_stale_index_not_blocked", TestIsBlockedStaleIndexEntry)
		t.Run("ipblock_revoked_not_blocked", TestIsBlockedRevoked)
		t.Run("ipblock_permanent_sentinel", TestCreatePermanentSentinel)
		t.Run("ipblock_revoke_idempotent", TestRevokeIdempotentAndNotFound)
		t.Run("ipblock_list_read_only", TestListReadOnlyFiltersAndPagination)
	})
}
