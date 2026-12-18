package content

import (
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	vodpublic "github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings (app/common/enum/ErrorCode.php) so the HTTP adapter maps them 1:1:
// not_found -> 404, validation_failed -> 422.
const (
	// CodeNotFound is the v11 not_found machine string (404): an unknown
	// `:type` (the default branch), a missing id, or an invisible row surfaced
	// by the underlying read models.
	CodeNotFound = "not_found"
	// CodeValidationFailed is the v11 validation_failed machine string (422): a
	// query value the art/manga list adapter could not convert to its target
	// type or that falls outside the v11 range/shape contract.
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrNotFound mirrors v11 ErrorCode::NotFound (404). It is returned by the
	// dispatch's default branch for an unknown `:type` (so a broken route
	// pattern degrades to "type does not exist", never a 500) and by Show for
	// an id that cannot be a valid row id.
	ErrNotFound = errors.New("openapi/content: not_found")

	// ErrValidationFailed mirrors v11 ErrorCode::ValidationFailed (422): the
	// art/manga list query carried an unknown key or a value outside the v11
	// range/shape contract.
	ErrValidationFailed = errors.New("openapi/content: validation_failed")
)

// Pagination is the v11 paginated envelope's pagination block (ApiResponse::
// paginated): page, per_page, total and ceil(total/per_page).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// ListResult is the Content::index output: the pagination envelope
// {items, pagination} plus the resolved Content-Language value. Items carries
// the read model's concrete list rows — vod: []vodpublic.ListItem, art/manga:
// []publicapi.Item — so the HTTP adapter projects them verbatim. The HTTP
// adapter turns Language into the `Content-Language` response header and wraps
// the envelope in the standard {status, data, trace_id} shape.
type ListResult struct {
	Items      []any
	Pagination Pagination
	Language   string
}

// DetailResult is the Content::show output: the read model's detail row plus
// the resolved Content-Language value. Data carries the concrete detail — vod:
// *vodpublic.Detail, art/manga: *publicapi.Detail.
type DetailResult struct {
	Data     any
	Language string
}

// Code returns the v11 machine code for err, or "" when err is not one of the
// known rejections reachable through this package (its own two sentinels plus
// the read models' and the auth/quota slices' codes). It is the assertion hook
// for tests and HTTP adapters. Delegation order is auth/quota first (the
// gate), then the read models; each delegated Code is idempotent and returns
// "" for foreign errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case auth.Code(err) != "":
		return auth.Code(err)
	case quota.Code(err) != "":
		return quota.Code(err)
	case vodpublic.Code(err) != "":
		return vodpublic.Code(err)
	case publicapi.Code(err) != "":
		return publicapi.Code(err)
	default:
		return ""
	}
}

// HTTPStatus maps err to its HTTP status. not_found -> 404; validation_failed
// (and the read models' 422 codes) -> 422; the auth 401/403 codes and the
// quota 429 codes are re-exported verbatim; anything else (an infrastructure
// error) -> 500.
func HTTPStatus(err error) int {
	switch Code(err) {
	case CodeNotFound:
		return http.StatusNotFound
	case CodeValidationFailed,
		publicapi.CodePasswordIncorrect, publicapi.CodePasswordNotRequired:
		return http.StatusUnprocessableEntity
	case auth.CodeSignatureInvalid, auth.CodeTimestampExpired, auth.CodeNonceReplayed:
		return http.StatusUnauthorized
	case auth.CodeDisabled, auth.CodeScopeDenied:
		return http.StatusForbidden
	case quota.CodeTooManyRequests, quota.CodeQuotaExceeded:
		return http.StatusTooManyRequests
	case publicapi.CodeDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
