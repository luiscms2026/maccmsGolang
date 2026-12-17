// This file implements the D18 「签到里程碑后台 CRUD」 admin slice
// (v11 SignMilestoneService, app/common/service/sign/SignMilestoneService.php,
// and app/admin/controller/SignMilestone.php) — the dictionary maintenance
// behind GET/POST/PUT/DELETE /admin/sign/milestones, permission points
// sign.read / sign.create / sign.update / sign.delete.
//
// Scope is exactly the admin CRUD decisions, nothing else:
//
//   - List with an optional status filter (status=nil means "no filter",
//     mirroring v11 `?status=` → null; a non-nil status outside {0,1} is
//     rejected validation_failed, mirroring the v11 controller), ordered
//     sort asc then days asc, and {items,total} pagination.
//   - Detail / Create / Update / Delete over the full sign_milestone row
//     (name, days, points, icon, description, sort, status, created_at,
//     updated_at).
//   - Field validation mirroring v11 SignMilestoneWriteValidate: on create
//     name is required (≤100 runes), days is required (≥1) and points is
//     required (≥0); icon/description are ≤255 runes; status ∈ {0,1}. On
//     update only the submitted fields are validated (v11 `sceneUpdate`
//     removes the `require` rules), so a partial PUT leaves every unsubmitted
//     column unchanged. An empty update (no submitted field) is rejected
//     validation_failed, mirroring the v11 controller's `$data === []` gate;
//     unknown-key rejection is the HTTP adapter's shape check and is out of
//     scope here.
//   - Reference deletion protection: deleting a milestone still referenced by
//     sign_milestone_log is rejected (sign_milestone_in_use). v11's
//     SignMilestoneService::delete does not guard this (it deletes and leaves
//     orphaned claim logs), so this is a Go-side hardening the task contract
//     requires; it follows the established *_in_use convention (class_in_use,
//     tag_in_use, user_group_in_use) and maps to HTTP 422.
//
// The milestone-claim decision (eligibility + idempotency) lives in
// milestone.go (Service.Claim) and is deliberately not re-modeled here. The
// "disable a milestone → member Claim returns sign_milestone_not_found"
// behaviour is the composition of this slice's Update(status=0) and
// Service.Claim's `status=1` lookup, exercised end-to-end in admin_test.go.
//
// Persistence is expressed through the AdminStore interface below; a GORM
// adapter plugs the v11 sign_milestone / sign_milestone_log tables without
// this package depending on any ORM or schema. Tests run against the in-memory
// store with synthetic values only.
//
// The permission-point names are declared as constants and their full
// name→(menu, actions) mapping is exposed by PermissionPoints() so the wiring
// phase can register them into permissions.DefaultCatalog() with a single
// append. This package never mutates the shared permission catalog, menus,
// routes or the DefaultCatalog seed — registering those points (and the
// Casbin binding behind the 401/403 responses) is the integrator's
// wiring-phase job, which is deliberately outside this slice's writable scope.
package milestone

import (
	"context"
	"errors"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// Permission points consumed by this admin slice, mirroring v11
// app/admin/route/route.php. The mapping is:
//
//	sign.read   — GET  /admin/sign/milestones      (List)
//	sign.read   — GET  /admin/sign/milestones/:id  (Detail)
//	sign.create — POST /admin/sign/milestones      (Create)
//	sign.update — PUT  /admin/sign/milestones/:id  (Update)
//	sign.delete — DELETE /admin/sign/milestones/:id (Delete)
const (
	PermSignRead   = "sign.read"
	PermSignCreate = "sign.create"
	PermSignUpdate = "sign.update"
	PermSignDelete = "sign.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the sign-in milestone admin endpoints. The integrator appends these to
// permissions.DefaultCatalog() (server/service/cmsadmin/permissions/catalog.go)
// to register the points; until then the points exist only as this contract and
// no role can be granted them (a catalog is a mapping, not a grant). Menu is
// left empty, mirroring the open_app.* points: the GVA menu that gates the
// sign-in admin page is not seeded yet, so these points grant API actions
// without controlling a menu until the menu wiring lands. The returned slice is
// freshly allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermSignRead,
			Group: "sign",
			Actions: []permissions.Action{
				{Path: "/admin/sign/milestones", Method: "GET"},
				{Path: "/admin/sign/milestones/:id", Method: "GET"},
			},
		},
		{
			Name:  PermSignCreate,
			Group: "sign",
			Actions: []permissions.Action{
				{Path: "/admin/sign/milestones", Method: "POST"},
			},
		},
		{
			Name:  PermSignUpdate,
			Group: "sign",
			Actions: []permissions.Action{
				{Path: "/admin/sign/milestones/:id", Method: "PUT"},
			},
		},
		{
			Name:  PermSignDelete,
			Group: "sign",
			Actions: []permissions.Action{
				{Path: "/admin/sign/milestones/:id", Method: "DELETE"},
			},
		},
	}
}

// Machine codes returned by this slice. not_found and validation_failed are
// shared v11 codes (ErrorCode::NotFound / ::ValidationFailed, HTTP 404 / 422).
// sign_milestone_in_use is Go-side hardening for the reference deletion
// protection the task contract requires (v11 has no such code for milestones);
// it follows the *_in_use convention and maps to HTTP 422.
const (
	// CodeAdminNotFound is `not_found` (404): an unknown id in detail/update/
	// delete. Distinct from milestone.go's CodeNotFound (sign_milestone_not_found),
	// which the claim path uses for a missing or disabled milestone.
	CodeAdminNotFound = "not_found"
	// CodeAdminValidation is `validation_failed` (422): a write rule (required
	// name/days/points, or an over-long / out-of-range / bad-status / empty
	// value) is violated.
	CodeAdminValidation = "validation_failed"
	// CodeSignMilestoneInUse is `sign_milestone_in_use` (422): deleting a
	// milestone still referenced by sign_milestone_log.
	CodeSignMilestoneInUse = "sign_milestone_in_use"
)

// Write length bounds, mirroring v11 SignMilestoneWriteValidate (mb_strlen,
// i.e. rune counts, not bytes).
const (
	nameMaxLength        = 100
	iconMaxLength        = 255
	descriptionMaxLength = 255
)

// timeLayout is the v11 datetime string form (date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// maxInt is the largest int on this platform, used by paginateAdmin to reject
// a hostile (page, perPage) whose (page-1)*perPage would overflow int before
// the bounds check could run.
const maxInt = int(^uint(0) >> 1)

// AdminError is a structured admin-CRUD failure carrying a v11 machine code so
// the HTTP adapter maps it 1:1.
type AdminError struct {
	Code string
}

func (e *AdminError) Error() string { return e.Code }

// Sentinel errors for the admin slice, mapped from v11 machine codes.
var (
	// ErrAdminNotFound mirrors v11 `not_found` (404).
	ErrAdminNotFound = &AdminError{Code: CodeAdminNotFound}
	// ErrAdminValidation mirrors v11 `validation_failed` (422).
	ErrAdminValidation = &AdminError{Code: CodeAdminValidation}
	// ErrMilestoneInUse mirrors `sign_milestone_in_use` (422): the milestone is
	// still referenced by sign_milestone_log.
	ErrMilestoneInUse = &AdminError{Code: CodeSignMilestoneInUse}
)

// AdminCode returns the v11 machine code of err, or "" when err is not one of
// this slice's errors. It is the assertion hook for tests and HTTP adapters.
func AdminCode(err error) string {
	var ae *AdminError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// AdminMilestone is the full sign_milestone row the admin endpoints expose,
// mirroring v11 SignMilestoneService::format. CreatedAt / UpdatedAt are the
// formatted datetime strings ("2006-01-02 15:04:05", empty when unset).
type AdminMilestone struct {
	ID          int64
	Name        string
	Days        int
	Points      int64
	Icon        string
	Description string
	Sort        int
	Status      int
	CreatedAt   string
	UpdatedAt   string
}

// WriteInput carries the write payload for create and update. A nil pointer
// means "not submitted": Create applies the v11 defaults for the optional
// fields (icon/description "", sort 0, status 1) and rejects a missing
// name/days/points; Update leaves a nil field unchanged.
type WriteInput struct {
	Name        *string
	Days        *int
	Points      *int64
	Icon        *string
	Description *string
	Sort        *int
	Status      *int
}

// empty reports whether no field is submitted (every pointer nil) — the v11
// `$data === []` shape the controller rejects before validation.
func (in WriteInput) empty() bool {
	return in.Name == nil && in.Days == nil && in.Points == nil &&
		in.Icon == nil && in.Description == nil && in.Sort == nil && in.Status == nil
}

// AdminStore is the persistence boundary for the admin CRUD. A GORM adapter
// implements it in production against the v11 sign_milestone /
// sign_milestone_log tables; in-memory test doubles back tests and local dev.
// Create, Save and Delete are the write paths; Create/Save are single-row
// dictionary writes (the whole unit of work, as in v11) while Delete owns the
// existence-check + reference-check + delete as one atomic unit (see below).
type AdminStore interface {
	// List returns every milestone row in no particular order; the service
	// applies the status filter, the sort (sort asc, then days asc) and the
	// pagination, keeping those rules a single reusable, testable concern.
	List(ctx context.Context) ([]AdminMilestone, error)
	// Find returns the milestone with the given id, or found=false.
	Find(ctx context.Context, id int64) (*AdminMilestone, bool, error)
	// Create inserts one milestone row and returns it with its assigned id.
	// The caller supplies the full row (including timestamps); the adapter owns
	// the id assignment.
	Create(ctx context.Context, m AdminMilestone) (*AdminMilestone, error)
	// Save rewrites the full milestone row for id and returns the refreshed
	// (re-read) row. The service pre-checks existence via Find; a missing id is
	// a data race the adapter surfaces as ErrAdminNotFound. The adapter must
	// return the committed row after the update, and must not treat a
	// zero-RowsAffected update as a miss (MySQL without CLIENT_FOUND_ROWS
	// reports 0 rows for a same-value update while the row still exists).
	Save(ctx context.Context, id int64, m AdminMilestone) (*AdminMilestone, error)
	// Delete atomically removes the milestone. The adapter must perform the
	// existence check, the sign_milestone_log reference check and the delete in
	// one transaction (locking the milestone row with SELECT ... FOR UPDATE on
	// MySQL so concurrent admin writes serialize; SQLite strips the clause and
	// serializes writers through its own write lock), so two concurrent deletes
	// of the same row yield exactly one success and one not_found. It returns:
	//
	//	nil               — deleted;
	//	ErrAdminNotFound  — no such row (not_found takes priority over in_use);
	//	ErrMilestoneInUse — referenced by sign_milestone_log.
	Delete(ctx context.Context, id int64) error
}

// AdminService implements the D18 签到里程碑后台 CRUD slice on top of an
// AdminStore. It owns the validation, normalization, filter/sort/pagination and
// reference-protection decisions; the store owns persistence. The clock is
// injectable and defaults to time.Now, mirroring v11's date('Y-m-d H:i:s') in
// the server's local time.
type AdminService struct {
	store AdminStore
	now   func() time.Time
}

// NewAdminService builds an admin CRUD service over the given store with the
// default clock.
func NewAdminService(store AdminStore) *AdminService {
	return &AdminService{store: store, now: time.Now}
}

// List returns the milestones ordered sort asc then days asc, optionally
// narrowed to a single status, paginated with a 1-indexed page and perPage.
// Total counts every matching row (not just the current page), mirroring v11
// SignMilestoneService::list's {items,total} shape. A status outside {0,1}
// returns ErrAdminValidation (the v11 controller rejects `?status=` outside
// ['0','1'] with validation_failed). An out-of-range page or a page/perPage
// below 1 yields an empty (non-nil) items slice, exactly like the sibling
// slices (the HTTP adapter enforces page>=1 and the per_page bound).
func (s *AdminService) List(ctx context.Context, status *int, page, perPage int) ([]AdminMilestone, int, error) {
	if status != nil && *status != StatusDisabled && *status != StatusEnabled {
		return nil, 0, ErrAdminValidation
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, 0, err
	}

	filtered := make([]AdminMilestone, 0, len(rows))
	for _, m := range rows {
		if status != nil && m.Status != *status {
			continue
		}
		filtered = append(filtered, m)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Sort != filtered[j].Sort {
			return filtered[i].Sort < filtered[j].Sort
		}
		return filtered[i].Days < filtered[j].Days
	})

	return paginateAdmin(filtered, page, perPage), len(filtered), nil
}

// Detail returns the milestone with the given id, or ErrAdminNotFound (not_found,
// 404) when it does not exist — mirroring v11 SignMilestoneService::detail.
func (s *AdminService) Detail(ctx context.Context, id int64) (*AdminMilestone, error) {
	m, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}
	return m, nil
}

// Create validates and normalizes the input and inserts a milestone. name/days/
// points are required (name ≤100 runes, days ≥1, points ≥0); the optional
// fields default per v11 normalize (icon/description "", sort 0, status 1). A
// violation returns ErrAdminValidation (validation_failed, 422).
func (s *AdminService) Create(ctx context.Context, in WriteInput) (*AdminMilestone, error) {
	if err := validateWrite(in, true); err != nil {
		return nil, err
	}
	row := normalizeWrite(in, nil)
	now := s.now().Format(timeLayout)
	row.CreatedAt = now
	row.UpdatedAt = now
	return s.store.Create(ctx, row)
}

// Update validates the submitted fields and rewrites only those fields,
// leaving every unsubmitted column unchanged (v11 `sceneUpdate` + the
// partial-row `update`). The v11 controller validates the shape and the field
// values before the service's existence check, so an empty input or an invalid
// field returns ErrAdminValidation (validation_failed) even when the id is
// unknown; an unknown id with a valid payload returns ErrAdminNotFound. The
// returned row is the post-update full row.
func (s *AdminService) Update(ctx context.Context, id int64, in WriteInput) (*AdminMilestone, error) {
	if in.empty() {
		return nil, ErrAdminValidation
	}
	if err := validateWrite(in, false); err != nil {
		return nil, err
	}

	current, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}

	merged := normalizeWrite(in, current)
	merged.ID = id
	merged.UpdatedAt = s.now().Format(timeLayout)
	return s.store.Save(ctx, id, merged)
}

// Delete removes a milestone by delegating to the store's atomic Delete. The
// store performs the existence check (ErrAdminNotFound), the sign_milestone_log
// reference check (ErrMilestoneInUse, sign_milestone_in_use) and the delete in
// one unit of work; a missing id surfaces not_found, never in_use. This keeps
// the reference protection the task contract requires atomic (v11's
// SignMilestoneService::delete omits the guard entirely).
func (s *AdminService) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// validateWrite enforces the v11 SignMilestoneWriteValidate rules. requireBase
// is true on create (name/days/points mandatory), false on update (only the
// submitted fields are validated; an empty submitted name is allowed because
// sceneUpdate removes the `require` rule while keeping `max:100`).
func validateWrite(in WriteInput, requireBase bool) error {
	if requireBase {
		if in.Name == nil || *in.Name == "" {
			return ErrAdminValidation
		}
		if in.Days == nil || *in.Days < 1 {
			return ErrAdminValidation
		}
		if in.Points == nil || *in.Points < 0 {
			return ErrAdminValidation
		}
	}
	if in.Name != nil && utf8.RuneCountInString(*in.Name) > nameMaxLength {
		return ErrAdminValidation
	}
	if in.Days != nil && *in.Days < 1 {
		return ErrAdminValidation
	}
	if in.Points != nil && *in.Points < 0 {
		return ErrAdminValidation
	}
	if in.Icon != nil && utf8.RuneCountInString(*in.Icon) > iconMaxLength {
		return ErrAdminValidation
	}
	if in.Description != nil && utf8.RuneCountInString(*in.Description) > descriptionMaxLength {
		return ErrAdminValidation
	}
	if in.Status != nil && *in.Status != StatusDisabled && *in.Status != StatusEnabled {
		return ErrAdminValidation
	}
	return nil
}

// normalizeWrite produces the full milestone row from a write input. For
// create (base==nil) it applies the v11 defaults (icon/description "", sort 0,
// status 1); for update (base!=nil) it starts from the current row and overlays
// only the submitted fields, mirroring v11
// `array_intersect_key(self::normalize($data), array_flip(array_keys($data)))`.
// The returned row's ID and timestamps are left to the caller (Create sets
// created_at/updated_at, Update sets updated_at only).
func normalizeWrite(in WriteInput, base *AdminMilestone) AdminMilestone {
	row := AdminMilestone{}
	if base != nil {
		row = *base
	} else {
		// v11 normalize defaults for create: icon/description/sort already
		// default to their zero values; status defaults to 1 (enabled).
		row.Status = StatusEnabled
	}
	if in.Name != nil {
		row.Name = *in.Name
	}
	if in.Days != nil {
		row.Days = *in.Days
	}
	if in.Points != nil {
		row.Points = *in.Points
	}
	if in.Icon != nil {
		row.Icon = *in.Icon
	}
	if in.Description != nil {
		row.Description = *in.Description
	}
	if in.Sort != nil {
		row.Sort = *in.Sort
	}
	if in.Status != nil {
		row.Status = *in.Status
	}
	return row
}

// paginateAdmin slices rows for a 1-indexed page of perPage items. A page past
// the end returns an empty (non-nil) slice; page or perPage below 1 also
// return an empty slice. A (page, perPage) whose offset would overflow int
// returns an empty slice rather than panicking or mis-slicing.
func paginateAdmin(rows []AdminMilestone, page, perPage int) []AdminMilestone {
	if page < 1 || perPage < 1 {
		return []AdminMilestone{}
	}
	if page-1 > maxInt/perPage {
		// (page-1)*perPage would overflow int: the page is necessarily past the
		// end of any in-memory slice.
		return []AdminMilestone{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []AdminMilestone{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
