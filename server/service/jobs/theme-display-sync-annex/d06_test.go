package themedisplaysyncannex

import "testing"

// TestD06 is the domain-06 builder entry for the theme-display:sync-annex command
// slice. The command has no dedicated G case in cases.tsv (it is carried by
// commands.tsv line 62: `06 theme-display:sync-annex
// app/common/command/ThemeDisplaySyncAnnex.php:18`), so this entry groups the
// v11 command contract — the mid=36 reference reconcile (claim unreferenced rows
// the config references, release stale theme-display rows), the "one reference
// per attachment, never steal another domain" rule, external-URL dropping, the
// wildcard path walk, the fail-closed safety caps and mis-wiring (including the
// missing disk-URL resolver) — under a stable sub-test name so
// `go test -run '^TestD06$'` selects real cases instead of silently matching
// zero tests.
func TestD06(t *testing.T) {
	t.Run("theme_display_sync_annex", func(t *testing.T) {
		t.Run("claims_referenced_row", TestReconcileClaimsReferencedRow)
		t.Run("skips_missing_ledger_row", TestReconcileSkipsMissingLedgerRow)
		t.Run("skips_external_url", TestReconcileSkipsExternalURL)
		t.Run("does_not_steal_other_domain", TestReconcileDoesNotStealOtherDomainReference)
		t.Run("releases_stale_reference", TestReconcileReleasesStaleReference)
		t.Run("keeps_current_reference", TestReconcileKeepsCurrentReference)
		t.Run("releases_wrong_disk", TestReconcileReleasesWrongDisk)
		t.Run("walks_wildcard_paths", TestReconcileWildcardPaths)
		t.Run("config_error_propagates", TestReconcileConfigErrorPropagates)
		t.Run("ledger_error_propagates", TestReconcileListErrorPropagates)
		t.Run("claim_error_propagates", TestReconcileClaimErrorPropagates)
		t.Run("release_error_propagates", TestReconcileReleaseErrorPropagates)
		t.Run("mis_wiring_fails_closed", TestReconcileMisWiringFailsClosed)
		t.Run("missing_disk_url_fails_closed", TestReconcileMissingDiskURLFailsClosed)
		t.Run("nil_disk_url_fails_closed", TestWithDiskURLNilFailsClosed)
		t.Run("too_many_images_fails_closed", TestReconcileTooManyImages)
		t.Run("too_many_references_fails_closed", TestReconcileTooManyReferences)
		t.Run("too_many_ledger_fails_closed", TestReconcileTooManyLedger)
		t.Run("command_fails_closed", TestCommandRunPropagatesReconcileError)
		t.Run("command_missing_disk_url_fails_closed", TestCommandRunMissingDiskURLFailsClosed)
	})
}
