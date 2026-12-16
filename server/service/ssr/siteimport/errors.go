// Package siteimport implements the D05 site import/export slice
// (05-ssr.md A2): SiteImportExportService.Preview/Import/Export over the
// v11 10-segment text format, mirroring app/common/service/
// SiteImportExportService.php.
package siteimport

import (
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

// Machine codes carried by this package's errors. They match the v11
// ErrorCode strings so an HTTP adapter can map them 1:1 to 422 responses.
// ErrDomainDuplicate is reused from the sites package (single source of truth
// for the `domain` table unique index); the rest are import/export-specific.
const (
	CodeValidationFailed       = "validation_failed"
	CodeUploadTooLarge         = "upload_too_large"
	CodeUploadExtForbidden     = "upload_ext_forbidden"
	CodeSiteImportTooManyLines = "site_import_too_many_lines"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed       = errors.New("siteimport: validation_failed")
	ErrUploadTooLarge         = errors.New("siteimport: upload_too_large")
	ErrUploadExtForbidden     = errors.New("siteimport: upload_ext_forbidden")
	ErrSiteImportTooManyLines = errors.New("siteimport: site_import_too_many_lines")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors (or the reused sites.ErrDomainDuplicate). It is the
// cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrUploadTooLarge):
		return CodeUploadTooLarge
	case errors.Is(err, ErrUploadExtForbidden):
		return CodeUploadExtForbidden
	case errors.Is(err, ErrSiteImportTooManyLines):
		return CodeSiteImportTooManyLines
	case errors.Is(err, sites.ErrDomainDuplicate):
		return sites.CodeDomainDuplicate
	default:
		return ""
	}
}
