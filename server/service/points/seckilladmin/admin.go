// Package seckilladmin implements the D18 「秒杀管理/列表」 service slice
// (v11 SeckillService::listActive + the admin CRUD behind
// GET/POST/PUT/DELETE /admin/seckills and PATCH /admin/seckills/status,
// app/common/service/seckill/SeckillService.php). It owns exactly two
// concerns, nothing else:
//
//   - ListActive: the public "running seckills" list (v11 listActive). It
//     returns every activity with status=1 inside its [start_at, end_at]
//     window — reusing seckill.Active (which wraps seckill.WithinWindow) for
//     the status+window decision — ordered id desc and paginated, each item
//     carrying the current user's purchased_count (via the store's
//     CountPurchases, the same contract as seckill.Store.CountPurchases) and
//     the limit_reached flag (via seckill.LimitReached).
//
//   - Admin CRUD: List (status/wd filter + pagination), Detail, Create,
//     Update (whole-row replacement), Delete (single), DeleteMany (batch
//     physical delete) and SetStatus (batch enable/disable). Field validation
//     mirrors v11 SeckillWriteValidate: name required ≤100 runes, target_type
//     must be vip_group, target_id ≥3, target_long required ≤20 runes
//     (non-whitelist values normalize to "month", v11 normalize), origin_points
//     ≥1, price_points ≥1, total ≥1, start_at/end_at are optional valid
//     datetimes ("2006-01-02 15:04:05", empty = unbounded), status ∈ {0,1}
//     (default 1). sold is server-maintained: Create forces 0 and Update never
//     touches it (v11 "sold 不受请求体影响"); per_user is hardcoded to 1 on
//     write (v11 normalize "每人限购恒为 1").
//
// The permission-point names are declared as constants and their full
// name→(menu, actions) mapping is exposed by PermissionPoints() so the wiring
// phase can register them into permissions.DefaultCatalog() with a single
// append. This package never mutates the shared permission catalog, menus,
// routes or the DefaultCatalog seed — registering those points (and the Casbin
// binding behind the 401/403 responses) is the integrator's wiring-phase job,
// which is deliberately outside this slice's writable scope.
//
// The target_id-must-reference-an-existing-user_group business rule (v11
// assertBusinessRules) is a cross-domain check (points → member) and is
// deliberately left to the integrator, mirroring how the sibling seckill
// purchase slice delegates vip_group resolution through its Vip boundary. This
// slice enforces only the field-level rule target_id ≥ 3.
package seckilladmin

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/seckill"
)

// Permission points consumed by this slice, mirroring v11
// app/admin/route/route.php:800–815. The mapping is:
//
//	seckill.read   — GET  /admin/seckills      (List)
//	seckill.read   — GET  /admin/seckills/:id  (Detail)
//	seckill.create — POST /admin/seckills      (Create)
//	seckill.update — PUT  /admin/seckills/:id  (Update)
//	seckill.update — PATCH /admin/seckills/status (SetStatus)
//	seckill.delete — DELETE /admin/seckills/:id (Delete)
//	seckill.delete — DELETE /admin/seckills     (DeleteMany)
const (
	PermSeckillRead   = "seckill.read"
	PermSeckillCreate = "seckill.create"
	PermSeckillUpdate = "seckill.update"
	PermSeckillDelete = "seckill.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the seckill admin endpoints. The integrator appends these to
// permissions.DefaultCatalog() (server/service/cmsadmin/permissions/catalog.go)
// to register the points; until then the points exist only as this contract and
// no role can be granted them (a catalog is a mapping, not a grant). Menu is
// left empty, mirroring the open_app.* points: the GVA menu that gates the
// seckill admin page is not seeded yet, so these points grant API actions
// without controlling a menu until the menu wiring lands. The returned slice is
// freshly allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermSeckillRead,
			Group: "seckill",
			Actions: []permissions.Action{
				{Path: "/admin/seckills", Method: "GET"},
				{Path: "/admin/seckills/:id", Method: "GET"},
			},
		},
		{
			Name:  PermSeckillCreate,
			Group: "seckill",
			Actions: []permissions.Action{
				{Path: "/admin/seckills", Method: "POST"},
			},
		},
		{
			Name:  PermSeckillUpdate,
			Group: "seckill",
			Actions: []permissions.Action{
				{Path: "/admin/seckills/:id", Method: "PUT"},
				{Path: "/admin/seckills/status", Method: "PATCH"},
			},
		},
		{
			Name:  PermSeckillDelete,
			Group: "seckill",
			Actions: []permissions.Action{
				{Path: "/admin/seckills/:id", Method: "DELETE"},
				{Path: "/admin/seckills", Method: "DELETE"},
			},
		},
	}
}

// Machine codes returned by this slice. not_found and validation_failed are the
// shared v11 codes (ErrorCode::NotFound / ::ValidationFailed, HTTP 404 / 422).
const (
	// CodeAdminNotFound is `not_found` (404): an unknown id in detail/update/
	// delete. Distinct from seckill.ErrSeckillNotFound (seckill_not_found), which
	// the purchase path uses — v11's admin CRUD uses the generic not_found.
	CodeAdminNotFound = "not_found"
	// CodeAdminValidation is `validation_failed` (422): a write rule (required
	// name/target_*, or an out-of-range / bad-status / bad-datetime value) is
	// violated.
	CodeAdminValidation = "validation_failed"
)

// Status values (v11 seckill.status, 0=停用 1=启用). They match the seckill
// package's StatusOffline / StatusOnline; the admin slice stores them as int to
// mirror the sign/coupon sibling slices and casts at the Active boundary.
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// Write length bounds, mirroring v11 SeckillWriteValidate (mb_strlen, i.e. rune
// counts, not bytes).
const (
	nameMaxLength       = 100
	targetLongMaxLength = 20
	wdMaxLength         = 100
)

// targetIDMin is v11 SeckillWriteValidate's `target_id egt:3` bound (group ids
// 1/2 are the guest/normal groups, so a seckill target must be a paid group).
const targetIDMin = 3

// datetimeLayout is the v11 datetime string form (date('Y-m-d H:i:s')) used by
// start_at / end_at / created_at and by seckill.WithinWindow's comparison.
const datetimeLayout = "2006-01-02 15:04:05"

// targetLongWhitelist is v11 SeckillService::DURATIONS' keys — the only
// target_long values with a defined duration tier. normalizeWrite falls back to
// "month" for any other (non-empty, ≤20 rune) value, mirroring v11
// SeckillService::normalize.
var targetLongWhitelist = map[string]bool{
	"day":   true,
	"week":  true,
	"month": true,
	"year":  true,
}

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

// AdminSeckill is the full `seckill` row the admin endpoints expose, mirroring
// v11 SeckillService::format. StartAt / EndAt are nil when unbounded (v11
// stores NULL for "no limit"); CreatedAt is the formatted datetime string.
type AdminSeckill struct {
	ID           int64
	Name         string
	TargetType   string
	TargetID     int64
	TargetLong   string
	OriginPoints int64
	PricePoints  int64
	Total        int64
	Sold         int64
	PerUser      int
	StartAt      *time.Time
	EndAt        *time.Time
	Status       int
	CreatedAt    string
}

// ActiveItem is one running-seckill list item (v11 listActive): the full
// formatted row plus the current user's purchased_count and limit_reached.
type ActiveItem struct {
	AdminSeckill
	PurchasedCount int
	LimitReached   bool
}

// ActivePage is the ListActive result, mirroring v11 listActive's
// {items, total} shape (total counts every running row, not just this page).
type ActivePage struct {
	Items []ActiveItem
	Total int
}

// WriteInput carries the create/update payload (whole-row replacement, v11
// SeckillWriteValidate + normalize). PerUser is not present: v11 normalize
// hardcodes per_user to 1. Sold is not present: it is server-maintained (Create
// forces 0, Update never touches it).
type WriteInput struct {
	Name         string
	TargetType   string
	TargetID     int64
	TargetLong   string
	OriginPoints int64
	PricePoints  int64
	Total        int64
	StartAt      string // empty → unbounded (NULL)
	EndAt        string // empty → unbounded (NULL)
	Status       *int   // nil → 1 (enabled)
}

// ListFilter carries the admin List query filters (v11 SeckillListValidate +
// adminList). Status nil means "no filter"; WD empty means "no keyword filter".
type ListFilter struct {
	Status *int
	WD     string
}

// Store is the persistence boundary for the seckilladmin slice. A GORM adapter
// implements it in production against the v11 seckill / seckill_user tables;
// an in-memory double backs tests and local development. List is deliberately
// unfiltered: the service applies the status/window filter and the id-desc
// sort so the rules stay a single reusable, testable concern. CountPurchases
// mirrors seckill.Store.CountPurchases (the same contract the purchase slice
// and the list endpoint share). Create/Save are the single-row write paths;
// Save must preserve sold and created_at (server-maintained columns). Delete is
// the atomic existence-check + delete unit of work.
type Store interface {
	// List returns every seckill row in no particular order.
	List(ctx context.Context) ([]AdminSeckill, error)
	// Find returns the row with the given id, or found=false.
	Find(ctx context.Context, id int64) (*AdminSeckill, bool, error)
	// Create inserts one row and returns it with its assigned id. The service
	// supplies the full row (including Sold=0 and CreatedAt); the adapter owns
	// the id assignment.
	Create(ctx context.Context, s AdminSeckill) (*AdminSeckill, error)
	// Save rewrites the settable columns for id (name, target_type, target_id,
	// target_long, origin_points, price_points, total, per_user, start_at,
	// end_at, status) and returns the refreshed full row. sold and created_at
	// are server-maintained and must NOT be overwritten. A missing id surfaces
	// ErrAdminNotFound.
	Save(ctx context.Context, id int64, s AdminSeckill) (*AdminSeckill, error)
	// Delete removes one row. A missing id surfaces ErrAdminNotFound.
	Delete(ctx context.Context, id int64) error
	// DeleteMany physically deletes the given ids, returning the number of rows
	// actually deleted (absent ids are ignored).
	DeleteMany(ctx context.Context, ids []int64) (int, error)
	// SetStatus sets status on the given ids and returns the number of rows
	// whose status actually changed (absent ids and rows already at the target
	// status are not counted).
	SetStatus(ctx context.Context, ids []int64, status int) (int, error)
	// CountPurchases returns the number of successful seckill_user rows for
	// (seckillID, userID), mirroring seckill.Store.CountPurchases.
	CountPurchases(ctx context.Context, seckillID, userID int64) (int, error)
}

// Service implements the D18 seckilladmin slice (ListActive + admin CRUD) on
// top of a Store. It owns validation, normalization, filter/sort/pagination and
// the status/window decisions; the store owns persistence. The clock is
// injectable and defaults to time.Now.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService builds a seckilladmin service over the given store with the
// default clock.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// ListActive returns the running seckill activities (status=1 and within
// [start_at, end_at] at the service clock), ordered id desc and paginated with
// a 1-indexed page and perPage. Each item carries the current user's
// purchased_count (0 when uid < 1, mirroring v11's purchaseCountsForUser
// empty-for-anonymous early return) and limit_reached (count >= max(1,
// per_user), via seckill.LimitReached). Total counts every running row, not
// just this page.
func (s *Service) ListActive(ctx context.Context, uid int64, page, perPage int) (*ActivePage, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}

	now := s.now()
	active := make([]AdminSeckill, 0, len(rows))
	for _, sk := range rows {
		if seckill.Active(seckill.Status(sk.Status), sk.StartAt, sk.EndAt, now) {
			active = append(active, sk)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID > active[j].ID })

	pageRows := paginate(active, page, perPage)
	items := make([]ActiveItem, 0, len(pageRows))
	for _, sk := range pageRows {
		count := 0
		if uid >= 1 {
			count, err = s.store.CountPurchases(ctx, sk.ID, uid)
			if err != nil {
				return nil, err
			}
		}
		items = append(items, ActiveItem{
			AdminSeckill:   sk,
			PurchasedCount: count,
			LimitReached:   seckill.LimitReached(count, sk.PerUser),
		})
	}

	return &ActivePage{Items: items, Total: len(active)}, nil
}

// List returns the admin seckill list ordered id desc, optionally narrowed to a
// single status and to rows whose name contains the wd keyword (a literal
// substring match — the in-memory analogue of v11's escaped LIKE), paginated
// with a 1-indexed page and perPage. Total counts every matching row. A status
// outside {0,1} or a wd longer than 100 runes returns ErrAdminValidation (the
// v11 controller rejects those with validation_failed).
func (s *Service) List(ctx context.Context, filter ListFilter, page, perPage int) ([]AdminSeckill, int, error) {
	if filter.Status != nil && *filter.Status != StatusDisabled && *filter.Status != StatusEnabled {
		return nil, 0, ErrAdminValidation
	}
	if utf8.RuneCountInString(filter.WD) > wdMaxLength {
		return nil, 0, ErrAdminValidation
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, 0, err
	}

	filtered := make([]AdminSeckill, 0, len(rows))
	for _, sk := range rows {
		if filter.Status != nil && sk.Status != *filter.Status {
			continue
		}
		if filter.WD != "" && !strings.Contains(sk.Name, filter.WD) {
			continue
		}
		filtered = append(filtered, sk)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID > filtered[j].ID })

	return paginate(filtered, page, perPage), len(filtered), nil
}

// Detail returns the seckill row with the given id, or ErrAdminNotFound
// (not_found, 404) when it does not exist.
func (s *Service) Detail(ctx context.Context, id int64) (*AdminSeckill, error) {
	sk, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}
	return sk, nil
}

// Create validates and normalizes the input and inserts a seckill row with
// Sold forced to 0 and CreatedAt set to the current clock (v11 normalize +
// create). A violation returns ErrAdminValidation (validation_failed, 422).
func (s *Service) Create(ctx context.Context, in WriteInput) (*AdminSeckill, error) {
	row, err := normalizeWrite(in)
	if err != nil {
		return nil, err
	}
	row.Sold = 0
	row.CreatedAt = s.now().Format(datetimeLayout)
	return s.store.Create(ctx, row)
}

// Update validates the input and rewrites the settable columns for id (whole-row
// replacement). sold and created_at are preserved by the store. An invalid
// input returns ErrAdminValidation (422) before the existence check, mirroring
// the sibling milestone slice; an unknown id with a valid payload returns
// ErrAdminNotFound (404).
func (s *Service) Update(ctx context.Context, id int64, in WriteInput) (*AdminSeckill, error) {
	row, err := normalizeWrite(in)
	if err != nil {
		return nil, err
	}
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrAdminNotFound
	}
	row.ID = id
	return s.store.Save(ctx, id, row)
}

// Delete removes a seckill row by delegating to the store's atomic existence
// check + delete. A missing id surfaces not_found (ErrAdminNotFound).
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// DeleteMany physically deletes the given ids, returning the count actually
// deleted (absent ids are ignored), mirroring v11 SeckillService::deleteMany.
func (s *Service) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	return s.store.DeleteMany(ctx, ids)
}

// SetStatus batch-enables/disables the given ids, returning the number of rows
// whose status actually changed (absent ids and rows already at the target
// status are not counted), mirroring v11 SeckillService::setStatus. A status
// outside {0,1} returns ErrAdminValidation.
func (s *Service) SetStatus(ctx context.Context, ids []int64, status int) (int, error) {
	if status != StatusDisabled && status != StatusEnabled {
		return 0, ErrAdminValidation
	}
	return s.store.SetStatus(ctx, ids, status)
}

// normalizeWrite validates the v11 SeckillWriteValidate rules and produces the
// normalized row (per_user hardcoded to 1, target_long whitelist fallback to
// "month", start_at/end_at parsed or nil, status default 1).
func normalizeWrite(in WriteInput) (AdminSeckill, error) {
	if in.Name == "" || utf8.RuneCountInString(in.Name) > nameMaxLength {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.TargetType != seckill.TargetTypeVipGroup {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.TargetID < targetIDMin {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.TargetLong == "" || utf8.RuneCountInString(in.TargetLong) > targetLongMaxLength {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.OriginPoints < 1 {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.PricePoints < 1 {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.Total < 1 {
		return AdminSeckill{}, ErrAdminValidation
	}
	startAt, ok := nullableDatetime(in.StartAt)
	if !ok {
		return AdminSeckill{}, ErrAdminValidation
	}
	endAt, ok := nullableDatetime(in.EndAt)
	if !ok {
		return AdminSeckill{}, ErrAdminValidation
	}
	if in.Status != nil && *in.Status != StatusDisabled && *in.Status != StatusEnabled {
		return AdminSeckill{}, ErrAdminValidation
	}

	targetLong := in.TargetLong
	if !targetLongWhitelist[targetLong] {
		targetLong = "month"
	}
	status := StatusEnabled
	if in.Status != nil {
		status = *in.Status
	}

	return AdminSeckill{
		Name:         in.Name,
		TargetType:   in.TargetType,
		TargetID:     in.TargetID,
		TargetLong:   targetLong,
		OriginPoints: in.OriginPoints,
		PricePoints:  in.PricePoints,
		Total:        in.Total,
		PerUser:      1, // v11 normalize hardcodes per_user=1
		StartAt:      startAt,
		EndAt:        endAt,
		Status:       status,
	}, nil
}

// nullableDatetime parses the v11 "2006-01-02 15:04:05" datetime string; an
// empty string is the unbounded (nil) sentinel (v11 nullableDatetime). ok is
// false when a non-empty string is not a valid datetime.
func nullableDatetime(s string) (*time.Time, bool) {
	if s == "" {
		return nil, true
	}
	t, err := time.Parse(datetimeLayout, s)
	if err != nil {
		return nil, false
	}
	return &t, true
}

// paginate slices rows for a 1-indexed page of perPage items. A page past the
// end returns an empty (non-nil) slice; page or perPage below 1 also return an
// empty slice (the HTTP adapter enforces page>=1 and the per_page bound).
func paginate(rows []AdminSeckill, page, perPage int) []AdminSeckill {
	if page < 1 || perPage < 1 {
		return []AdminSeckill{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []AdminSeckill{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
