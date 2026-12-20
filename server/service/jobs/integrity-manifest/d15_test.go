package integritymanifest

import "testing"

// TestD15 is the D15 domain entry for the `integrity:manifest` command slice.
// It aggregates the acceptance cases for the baseline generator (v11
// IntegrityManifest command/service) under stable sub-test names so
// `go test -run '^TestD15$'` selects real cases and never silently matches
// zero tests.
//
// 覆盖的 V（trace 域 15，integrity:manifest 命令）：清单生成写入对象存储、
// 排除规则（顶层 + public/storage 嵌套 + vendor 门控）、--bundle 落本地文件、
// 以及 fail-closed（对象存储/写文件/扫描失败绝不伪报成功）。
// 未接线（属整合人串行接线，本切片不重复实现）：命令/schedule 注册、
// RustFS 生产适配器、CLI 参数解析与退出码映射。
func TestD15(t *testing.T) {
	t.Run("generate_writes_manifest_to_store", func(t *testing.T) {
		TestGenerateWritesManifestToStore(t)
	})
	t.Run("generate_wire_shape_matches_v11", func(t *testing.T) {
		TestGenerateWireShapeMatchesV11(t)
	})
	t.Run("generate_fail_closed_on_store_failure", func(t *testing.T) {
		TestGenerateFailClosedOnStoreFailure(t)
	})
	t.Run("generate_fail_closed_on_nil_store", func(t *testing.T) {
		TestGenerateFailClosedOnNilStore(t)
	})
	t.Run("generate_fail_closed_on_scan_error", func(t *testing.T) {
		TestGenerateFailClosedOnScanError(t)
	})
	t.Run("generate_bundle_writes_local_file", func(t *testing.T) {
		TestGenerateBundleWritesLocalFile(t)
	})
	t.Run("generate_bundle_fail_closed_on_write_failure", func(t *testing.T) {
		TestGenerateBundleFailClosedOnWriteFailure(t)
	})
	t.Run("generate_include_vendor_affects_count", func(t *testing.T) {
		TestGenerateIncludeVendorAffectsCount(t)
	})
	t.Run("scan_excludes_top_level", func(t *testing.T) {
		TestScanLocalFilesExcludesTopLevel(t)
	})
	t.Run("scan_excludes_nested_prefix", func(t *testing.T) {
		TestScanLocalFilesExcludesNestedPrefix(t)
	})
	t.Run("scan_vendor_gated_by_flag", func(t *testing.T) {
		TestScanLocalFilesVendorGatedByFlag(t)
	})
	t.Run("scan_skips_symlinks", func(t *testing.T) {
		TestScanLocalFilesSkipsSymlinks(t)
	})
	t.Run("scan_fail_on_missing_root", func(t *testing.T) {
		TestScanLocalFilesFailOnMissingRoot(t)
	})
	t.Run("scan_bundle_file_excluded", func(t *testing.T) {
		TestScanLocalFilesBundleFileExcluded(t)
	})
	t.Run("scan_hashes_regular_files", func(t *testing.T) {
		TestScanLocalFilesHashesRegularFiles(t)
	})
}
