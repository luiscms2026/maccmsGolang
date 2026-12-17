package templatemarket

import "errors"

// Error is a v11 machine-code error, mirroring the pattern used across the
// server/service packages (e.g. templatepkg.Error and storage.Error). Code(err)
// is the assertion hook for tests and HTTP adapters; Msg carries the
// human-readable rejection detail (v11 logs it, never echoes it back to the
// caller).
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string {
	if e.Msg != "" {
		return e.Code + ": " + e.Msg
	}
	return e.Code
}

// Code returns the v11 machine code of err, or "" when err is not one of this
// package's errors (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Detail returns the log-only rejection detail carried by err, or "" when
// there is none. It must not be exposed to the HTTP caller (v11 "细节只进日志").
func Detail(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return ""
}

// Sentinel failures carrying the v11 ErrorCode machine strings
// (app/common/enum/ErrorCode.php) and their HTTP status:
//
//	template_market_disabled        -> 422
//	template_catalog_unavailable    -> 502
//	template_market_item_not_found  -> 404
//	template_dir_conflict           -> 409
//	template_package_invalid        -> 422
//	template_not_installed          -> 404
//	template_package_unavailable    -> 422
//	validation_failed               -> 422
var (
	// ErrMarketDisabled mirrors `template_market_disabled` (422): the
	// template_market switch is not enabled.
	ErrMarketDisabled = &Error{Code: "template_market_disabled"}
	// ErrCatalogUnavailable mirrors `template_catalog_unavailable` (502): the
	// signed catalog could not be fetched / verified / validated, with no
	// verified backup to fall back to.
	ErrCatalogUnavailable = &Error{Code: "template_catalog_unavailable"}
	// ErrMarketItemNotFound mirrors `template_market_item_not_found` (404): no
	// catalog item matches the requested id.
	ErrMarketItemNotFound = &Error{Code: "template_market_item_not_found"}
	// ErrDirConflict mirrors `template_dir_conflict` (409): the item's dir is
	// one of the builtin template packages.
	ErrDirConflict = &Error{Code: "template_dir_conflict"}
	// ErrPackageInvalid mirrors `template_package_invalid` (422): download /
	// sha256 verify / unzip / file whitelist / whole-package gate / object-store
	// write failed. Use invalidPackage(detail) to carry the log-only detail.
	ErrPackageInvalid = &Error{Code: "template_package_invalid"}
	// ErrNotInstalled mirrors `template_not_installed` (404): activate on a dir
	// with no installed version, or a version not among the installed set.
	ErrNotInstalled = &Error{Code: "template_not_installed"}
	// ErrPackageUnavailable mirrors `template_package_unavailable` (422): the
	// target version could not be materialized (pre-warmed) on this node.
	ErrPackageUnavailable = &Error{Code: "template_package_unavailable"}
	// ErrValidation mirrors `validation_failed` (422): invalid dir name or
	// version string on activate.
	ErrValidation = &Error{Code: "validation_failed"}

	// ErrActivateNotWired is returned by Activate when no ActivateStore has been
	// injected (template.active persistence is the integrator's wiring). It is
	// returned BEFORE any pointer is switched.
	ErrActivateNotWired = errors.New("templatemarket: activate store not wired")
)

// invalidPackage returns a template_package_invalid error carrying the log-only
// detail (v11 TemplateMarketService::reject: the detail is logged, the thrown
// exception carries only the machine code).
func invalidPackage(detail string) *Error {
	return &Error{Code: "template_package_invalid", Msg: detail}
}
