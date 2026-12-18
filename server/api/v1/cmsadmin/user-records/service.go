// Package userrecords implements the D08 「后台会员行为记录」 HTTP slice:
//
//	GET    /admin/user-records  全站记录分页列表（跨用户，含筛选）
//	DELETE /admin/user-records  批量物理删除（{ids: int[]}）
//
// mirroring v11 app/admin/controller/UserRecord.php (index/destroy) and
// UserRecordService::adminList/adminDelete
// (app/common/service/UserRecordService.php:1216,1281), reference/raw/trace.tsv
// V36050 / V36123.
//
// This slice is deliberately separate from the front-end member record slices:
// service/member/recordread.List is strictly per-user (v11 UserRecordService::
// list), and service/member/admin documents 行为记录列表与批量删 as a separate
// owner (admin.go:36). The admin list reads the whole `user_record` table
// across every user and applies the v11 batch user_name / title enrichment, so
// it owns its own GORM Store over `user_record` (plus `user` and the seven
// content tables for enrichment) instead of reusing the member recordread
// Store.
//
// Validation is strict (v11 ConcernsStrictIntegers + the admin list query
// whitelist ALLOWED_ADMIN_LIST_QUERY_KEYS):
//
//   - unknown query keys → 422 validation_failed;
//   - mid/type/user_id must be strict non-negative integers (no sign, no
//     fraction/exponent, no leading zero) and fit the column width;
//   - from/to must be valid dates, must be both-or-neither, and the range must
//     not exceed 90 days (ADMIN_LIST_MAX_RANGE_SECONDS);
//   - page 1..1e9, per_page 1..100 (v11 Pagination);
//   - DELETE ids must be a JSON list of 1..1000 strict positive integers.
//
// The identity gate (bearerAuth) and the coarse permission points
// (user_record.read / user_record.delete) are enforced against an injected
// ActorResolver in the HTTP adapter (api.go). The real Casbin/JWT middleware,
// the permission-catalog registration, the route mounting and the user_record
// table migration are the integrator's wiring jobs — this package never
// touches shared registries, the global router, go.mod/go.sum or other paths.
//
// Tests run against synthetic SQLite data only; no database, network or real
// data is involved.
package userrecords

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// Permission points consumed by this slice (v11 app/admin/route/route.php:729,731).
const (
	PermUserRecordRead   = "user_record.read"
	PermUserRecordDelete = "user_record.delete"
)

// adminListMaxRangeSeconds is v11 UserRecordService::ADMIN_LIST_MAX_RANGE_SECONDS:
// the created_at filter span upper bound for the admin list (business event
// record volume, not access_log-style sampled logs).
const adminListMaxRangeSeconds = 90 * 86400

// Pagination / ids bounds, mirroring v11 Pagination (page 1..1e9,
// per_page 1..100) and UserRecordIdsValidate (ids 1..1000 positive int64).
const (
	pageMax    = 1000000000
	perPageMax = 100
	idsMax     = 1000
)

// Item is one admin user_record row (v11 UserRecordService::adminFormat): the
// full user_record column set plus the resolved user_name (user table, nick_name
// falling back to name) and title (content table by mid+rid, empty when the
// content row is absent). CreatedAt is nil when the column is NULL.
type Item struct {
	ID        int64   `json:"id"`
	UserID    uint32  `json:"user_id"`
	UserName  string  `json:"user_name"`
	Mid       uint8   `json:"mid"`
	Type      uint8   `json:"type"`
	Rid       uint32  `json:"rid"`
	Title     string  `json:"title"`
	Sid       uint8   `json:"sid"`
	Nid       uint16  `json:"nid"`
	Points    uint16  `json:"points"`
	Position  uint32  `json:"position"`
	Duration  uint32  `json:"duration"`
	Touch     uint64  `json:"touch"`
	CreatedAt *string `json:"created_at"`
}

// Filter is the validated admin list filter. From/To are the raw date strings
// ("" = not set) passed through to the SQL whereBetween; the Service parses
// them only for the 90-day range check. Page/PerPage are always >= 1 after the
// HTTP adapter applies defaults.
type Filter struct {
	Mid     *uint8
	Type    *uint8
	UserID  *uint32
	From    string
	To      string
	Page    int
	PerPage int
}

// Store is the persistence boundary for the admin user-record slice. A GORM
// adapter (GormStore) implements it in production over the v11 `user_record`
// table (with the batch user_name / title enrichment); tests back it with
// SQLite.
type Store interface {
	// List returns a page of admin records matching f, ordered id DESC, plus
	// the total matching count (before pagination). Enrichment (user_name,
	// title) is applied by the adapter.
	List(ctx context.Context, f Filter) (ListResult, error)
	// DeleteBatch physically deletes the rows with the given ids and returns
	// the number actually deleted (absent ids are skipped — v11 whereIn delete).
	DeleteBatch(ctx context.Context, ids []int64) (int64, error)
}

// ListResult is Store.List's answer.
type ListResult struct {
	Items []Item
	Total int64
}

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the user_record.read / user_record.delete endpoints. The integrator
// appends these to permissions.DefaultCatalog() to register the points (a
// catalog declaration, not a grant); until then the points exist only as this
// contract and no role can be granted them. Menu is left empty: the GVA menu
// that gates the user-records admin page is not seeded yet.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermUserRecordRead,
			Group: "user_record",
			Actions: []permissions.Action{
				{Path: "/admin/user-records", Method: "GET"},
			},
		},
		{
			Name:  PermUserRecordDelete,
			Group: "user_record",
			Actions: []permissions.Action{
				{Path: "/admin/user-records", Method: "DELETE"},
			},
		},
	}
}

// CodeValidationFailed is the 422 machine code for every validation failure
// owned by this slice. It matches v11 ErrorCode::ValidationFailed.
const CodeValidationFailed = "validation_failed"

// ErrValidation is the single sentinel for the slice's validation failures.
// Every distinct rule maps to the same v11 machine code (validation_failed),
// so a single sentinel is enough; the HTTP adapter maps it to 422.
var ErrValidation = errors.New("userrecords: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// slice's known errors.
func Code(err error) string {
	if errors.Is(err, ErrValidation) {
		return CodeValidationFailed
	}
	return ""
}

// Service implements the admin user-record slice on top of a Store.
type Service struct {
	store Store
}

// New returns a Service backed by store. A nil store fails every operation (a
// misconfigured Service never silently returns empty reads or silently no-ops
// a delete).
func New(store Store) *Service {
	if store == nil {
		store = nilStore{}
	}
	return &Service{store: store}
}

// List validates the cross-field from/to rules (both-or-neither, ≤ 90 days)
// then delegates to the store. It is a pure read: no side effects.
func (s *Service) List(ctx context.Context, f Filter) (ListResult, error) {
	if err := validateDateRange(f.From, f.To); err != nil {
		return ListResult{}, err
	}
	return s.store.List(ctx, f)
}

// Delete physically deletes the rows with the given ids (after dedupe, mirroring
// v11 UserRecordService::adminDelete's array_unique) and returns the count
// actually deleted. An empty list is a no-op returning 0.
func (s *Service) Delete(ctx context.Context, ids []int64) (int64, error) {
	unique := dedupeIDs(ids)
	if len(unique) == 0 {
		return 0, nil
	}
	return s.store.DeleteBatch(ctx, unique)
}

// validateDateRange enforces v11 UserRecordService::adminList's cross-field
// rule: from and to must be both present or both absent (xor → validation),
// and when present the range must be non-empty and ≤ 90 days. It is called
// after the HTTP adapter has already rejected non-date from/to values, but it
// re-parses defensively (mirroring the PHP strtotime re-check).
func validateDateRange(from, to string) error {
	hasFrom := from != ""
	hasTo := to != ""
	if hasFrom != hasTo {
		return ErrValidation
	}
	if !hasFrom {
		return nil
	}
	fromTs, okFrom := parseAdminDate(from)
	toTs, okTo := parseAdminDate(to)
	if !okFrom || !okTo || toTs.Before(fromTs) ||
		int64(toTs.Sub(fromTs).Seconds()) > adminListMaxRangeSeconds {
		return ErrValidation
	}
	return nil
}

// parseAdminDate parses the from/to date strings the v11 validator accepts
// (`date` rule → strtotime !== false). The admin list only ever passes Y-m-d or
// Y-m-d H:i:s forms; anything else is rejected. Parsing is in local time, the
// same location the PHP strtotime uses.
func parseAdminDate(s string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseStrictUint parses s as a strict non-negative integer (v11
// ConcernsStrictIntegers::strictUint): all ASCII digits, no sign, no leading
// zero unless the whole value is "0". It rejects "", "01", "+1", "-1", "1.5",
// "1e3" and non-digit text.
func parseStrictUint(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// dedupeIDs returns the ids in first-seen order with duplicates (and any
// non-positive defensive value) removed, mirroring v11 array_values(
// array_unique($ids)).
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// errNotConfigured is returned by the nil-store fallback so a misconfigured
// Service never silently returns empty reads or silently no-ops a delete.
var errNotConfigured = errors.New("userrecords: store not configured")

// nilStore is the nil-store fallback: every operation fails.
type nilStore struct{}

func (nilStore) List(context.Context, Filter) (ListResult, error) {
	return ListResult{}, errNotConfigured
}

func (nilStore) DeleteBatch(context.Context, []int64) (int64, error) {
	return 0, errNotConfigured
}
