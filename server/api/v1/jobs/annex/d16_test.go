package annex

import "testing"

// TestD16 is the D16 domain entry for the annex HTTP adapter slice. It
// aggregates the acceptance assertions under the project's domain test name so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("identity_and_permission_default_deny", func(t *testing.T) {
		TestAllEndpointsUnauthorizedWhenIdentityUnresolved(t)
		TestReadEndpointsForbiddenWithoutAnnexRead(t)
		TestDeleteEndpointsForbiddenWithoutManageOrDelete(t)
	})
	t.Run("index_pagination_and_mid_rid_filter", func(t *testing.T) {
		TestIndexPaginatesAndPassesMidRidFilters(t)
		TestGormListerPaginatesAndFiltersByMidRid(t)
		TestGormListerPaginatesIdDescending(t)
		TestGormListerKeywordSQLUsesPortableEscape(t)
		TestGormListerKeywordMatchesLiterals(t)
	})
	t.Run("show_and_destroy_reference_guard_and_force", func(t *testing.T) {
		TestShowReturnsRecord(t)
		TestShowNotFound(t)
		TestDestroyReferencedWithoutForce422RowAndObjectStay(t)
		TestDestroyForceDeletesObjectAndRow(t)
		TestDestroyNotFound404(t)
	})
	t.Run("batch_delete_whole_batch_refusal", func(t *testing.T) {
		TestBatchDeleteReferencedRefused422NothingDeleted(t)
		TestBatchDeleteSucceeds(t)
	})
	t.Run("files_browse_path_validation", func(t *testing.T) {
		TestFilesRejectsInvalidPath(t)
		TestFilesListsRoots(t)
	})
}
