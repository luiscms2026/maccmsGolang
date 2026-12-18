// Package couponadmin implements the D18 「优惠券后台 CRUD」 service slice
// (v11 CouponService adminList / create / update / delete / deleteMany behind
// GET/POST/PUT/DELETE /admin/coupons and DELETE /admin/coupons,
// app/common/service/coupon/CouponService.php + app/admin/controller/Coupon.php
// + CouponListValidate / CouponWriteValidate / CouponIdsValidate). It owns the
// admin CRUD decisions and nothing else:
//
//   - List with the v11 admin filters (status / scene / type / validity / wd)
//     and {items,total} pagination ordered id desc. The validity filter
//     classifies active vs expired by end_at only (v11 CouponService::adminList
//     mirrors v10 Coupon::index and never consults start_at), so it is a
//     list-filter concern, not a reuse of the claim window. The raw query-string
//     → typed query translation lives in DecodeAdminCouponQuery (decode.go): it
//     enforces the v11 controller's two shape gates — array_diff_key against
//     the status/scene/type/validity/wd/page/per_page whitelist (unknown key →
//     ErrUnknownKey, validation_failed 422) and CouponListValidate's per-field
//     rules (status ∈ {0,1}, scene ∈ {all,recharge,vip}, type ∈ {amount,
//     discount}, validity ∈ {active,expired}, wd ≤100 runes, page ≥1,
//     per_page ∈ [1,100]) — leaving only the cross-field filter application to
//     List.
//   - Detail / Create / Update (whole-row replacement) / Delete / DeleteMany
//     (batch physical delete) over the full coupon row (name, type, value,
//     min_price, scene, target, total, received, used, per_user, start_at,
//     end_at, status, created_at).
//   - Field validation mirroring v11 CouponWriteValidate + the write-side
//     assertBusinessRules that belong to the admin slice: name required ≤100
//     runes, min_price a non-negative decimal, total ≥0, status ∈ {0,1},
//     start_at/end_at optional valid datetimes, and the scene-specific target
//     shape (scene=vip → {"groups":[...],"longs":[...]}, groups are integers
//     ≥3 and longs are day/week/month/year; scene=recharge → a JSON list).
//     The type/value/scene/start_at<end_at rules are NOT re-implemented here —
//     they are reused verbatim from coupon.Validate (coupon/coupon.go), which
//     is the shared write-side window+threshold gate. received/used are
//     server-maintained (Create forces 0, Update never touches them); per_user
//     is hardcoded to 1 on write (v11 normalize "每人限领恒为 1", issue #823).
//   - Reference deletion protection: deleting a coupon still referenced by
//     coupon_user is rejected (coupon_in_use). v11 CouponService::delete has no
//     such guard (it deletes and leaves orphaned coupon_user rows), so this is
//     Go-side hardening the task contract requires, following the established
//     *_in_use convention (class_in_use, tag_in_use, user_group_in_use,
//     sign_milestone_in_use, task_in_use) and mapping to HTTP 422. The batch
//     DeleteMany applies the same rule: referenced ids are skipped, only the
//     unreferenced rows are physically deleted, so no coupon_user row is ever
//     orphaned.
//
// The claim/list/mine decisions (validity window, claim transaction, mine list)
// live in the coupon package (coupon/coupon.go, claim.go, mine.go) and are
// deliberately not re-modeled here. This slice only composes the shared
// coupon.Validate write gate.
//
// The permission-point names are declared as constants and their full
// name→(menu, actions) mapping is exposed by PermissionPoints() so the wiring
// phase can register them into permissions.DefaultCatalog() with a single
// append. This package never mutates the shared permission catalog, menus,
// routes or the DefaultCatalog seed — registering those points (and the Casbin
// binding behind the 401/403 responses) is the integrator's wiring-phase job,
// which is deliberately outside this slice's writable scope.
//
// The cross-domain target existence checks (PaymentDriverRegistry for
// scene=recharge and user_group existence for scene=vip groups) are likewise
// left to the integrator, mirroring how the sibling seckilladmin slice defers
// its target_id-must-reference-a-user_group rule. This slice enforces only the
// field-level target shape.
package couponadmin

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
)

// Permission points consumed by this slice, mirroring v11
// app/admin/route/route.php:784-794. The mapping is:
//
//	coupon.read   — GET    /admin/coupons      (List)
//	coupon.create — POST   /admin/coupons      (Create)
//	coupon.update — PUT    /admin/coupons/:id  (Update)
//	coupon.delete — DELETE /admin/coupons/:id  (Delete)
//	coupon.delete — DELETE /admin/coupons      (DeleteMany)
//
// v11 has no GET /admin/coupons/:id (show) route, so the Detail service method
// is deliberately not mapped to a permission action — it exists for the admin
// UI edit-form read and future wiring, not as a fabricated route.
const (
	PermCouponRead   = "coupon.read"
	PermCouponCreate = "coupon.create"
	PermCouponUpdate = "coupon.update"
	PermCouponDelete = "coupon.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the coupon admin endpoints. The integrator appends these to
// permissions.DefaultCatalog() (server/service/cmsadmin/permissions/catalog.go)
// to register the points; until then the points exist only as this contract and
// no role can be granted them (a catalog is a mapping, not a grant). Menu is
// left empty, mirroring the sign.* / seckill.* / open_app.* points: the GVA
// menu that gates the coupon admin page is not seeded yet, so these points
// grant API actions without controlling a menu until the menu wiring lands. The
// returned slice is freshly allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermCouponRead,
			Group: "coupon",
			Actions: []permissions.Action{
				{Path: "/admin/coupons", Method: "GET"},
			},
		},
		{
			Name:  PermCouponCreate,
			Group: "coupon",
			Actions: []permissions.Action{
				{Path: "/admin/coupons", Method: "POST"},
			},
		},
		{
			Name:  PermCouponUpdate,
			Group: "coupon",
			Actions: []permissions.Action{
				{Path: "/admin/coupons/:id", Method: "PUT"},
			},
		},
		{
			Name:  PermCouponDelete,
			Group: "coupon",
			Actions: []permissions.Action{
				{Path: "/admin/coupons/:id", Method: "DELETE"},
				{Path: "/admin/coupons", Method: "DELETE"},
			},
		},
	}
}

// Machine codes returned by this slice. not_found and validation_failed are the
// shared v11 codes (ErrorCode::NotFound / ::ValidationFailed, HTTP 404 / 422);
// coupon_in_use is Go-side hardening for the reference deletion protection the
// task contract requires (v11 has no such code for coupons), following the
// *_in_use convention and mapping to HTTP 422.
const (
	// CodeAdminNotFound is `not_found` (404): an unknown id in detail/update/
	// delete. Distinct from coupon.CodeCouponNotFound (coupon_not_found), which
	// the claim path uses — v11's admin CRUD uses the generic not_found.
	CodeAdminNotFound = "not_found"
	// CodeAdminValidation is `validation_failed` (422): a write rule (required
	// name, or an out-of-range / bad-status / bad-datetime / bad-target value)
	// is violated.
	CodeAdminValidation = "validation_failed"
	// CodeCouponInUse is `coupon_in_use` (422): deleting a coupon still
	// referenced by coupon_user.
	CodeCouponInUse = "coupon_in_use"
)

// Status values (v11 coupon.status, 0=停用 1=启用). They are untyped ints so
// the admin slice's Status int field compares against them directly; the coupon
// package carries the same values as int8.
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// Validity filter values (v11 CouponListValidate). active = not expired
// (end_at IS NULL OR end_at >= now); expired = expired (end_at IS NOT NULL AND
// end_at < now). start_at never participates (v10 Coupon::index semantics).
const (
	validityActive  = "active"
	validityExpired = "expired"
)

// Write length bounds, mirroring v11 CouponListValidate / CouponWriteValidate
// (mb_strlen, i.e. rune counts, not bytes).
const (
	nameMaxLength = 100
	wdMaxLength   = 100
)

// minTargetGroupID is v11 CouponService::MIN_TARGET_GROUP_ID: scene=vip target
// groups may only reference VIP groups (group ids 1/2 are guest/normal).
const minTargetGroupID = 3

// vipLongWhitelist is v11 CouponService::assertValidVipTarget's allowed
// duration tiers for scene=vip target longs.
var vipLongWhitelist = map[string]bool{
	"day":   true,
	"week":  true,
	"month": true,
	"year":  true,
}

// datetimeLayout is the v11 datetime string form (date('Y-m-d H:i:s')) used by
// start_at / end_at / created_at.
const datetimeLayout = "2006-01-02 15:04:05"

// maxInt is the largest int on this platform, used by paginate to reject a
// hostile (page, perPage) whose (page-1)*perPage would overflow int before the
// bounds check could run.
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
	// ErrCouponInUse mirrors `coupon_in_use` (422): the coupon is still
	// referenced by coupon_user.
	ErrCouponInUse = &AdminError{Code: CodeCouponInUse}
	// ErrUnknownKey reports a query key outside the /admin/coupons whitelist
	// (v11 Coupon::index `array_diff_key`). It is a distinct sentinel so tests
	// assert the unknown-key rule via errors.Is while AdminCode still collapses
	// to validation_failed (422) — the same 422 the v11 controller throws.
	ErrUnknownKey = &AdminError{Code: CodeAdminValidation}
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

// AdminCoupon is the full `coupon` row the admin endpoints expose, mirroring
// v11 CouponService::format. Value / MinPrice are the decimal(10,2) column
// strings exactly as stored ("50.00", "0.90"); Target is the raw JSON string
// ("" = unlimited/null) — the HTTP adapter decodes it to the v11 array/object
// shape. StartAt / EndAt are nil when unbounded (v11 stores NULL); CreatedAt is
// the formatted datetime string.
type AdminCoupon struct {
	ID        int64
	Name      string
	Type      string
	Value     string
	MinPrice  string
	Scene     string
	Target    string
	Total     int64
	Received  int64
	Used      int64
	PerUser   int
	StartAt   *time.Time
	EndAt     *time.Time
	Status    int
	CreatedAt string
}

// WriteInput carries the create/update payload (whole-row replacement, v11
// CouponWriteValidate + normalize). PerUser is not present: v11 normalize
// hardcodes per_user to 1 (issue #823). Received/Used are not present: they are
// server-maintained (Create forces 0, Update never touches them).
type WriteInput struct {
	Name     string // required, ≤100 runes
	Type     string // required, amount|discount (enforced via coupon.Validate)
	Value    string // required decimal; amount>0, discount 0<ratio<1 (via coupon.Validate)
	MinPrice string // optional non-negative decimal, default "0.00"
	Scene    string // optional all|recharge|vip, default "all"
	Target   string // optional raw JSON; "" = unlimited/null
	Total    int64  // optional ≥0, default 0
	StartAt  string // optional datetime, "" → unbounded (NULL)
	EndAt    string // optional datetime, "" → unbounded (NULL)
	Status   *int   // nil → 1 (enabled)
}

// ListFilter carries the admin List query filters (v11 CouponListValidate +
// adminList). A nil Status and empty Scene/Type/Validity/WD mean "no filter".
type ListFilter struct {
	Status   *int
	Scene    string // "", all, recharge, vip
	Type     string // "", amount, discount
	Validity string // "", active, expired
	WD       string // keyword over name (literal substring)
}

// Store is the persistence boundary for the couponadmin slice. A GORM adapter
// implements it in production against the v11 coupon / coupon_user tables; an
// in-memory double backs tests and local development. List is deliberately
// unfiltered: the service applies the status/scene/type/validity/wd filter and
// the id-desc sort so the rules stay a single reusable, testable concern.
// Create/Save are the single-row write paths; Save must preserve received,
// used and created_at (server-maintained columns). Delete owns the
// existence-check + coupon_user reference-check + delete as one atomic unit of
// work; DeleteMany applies the same reference rule to a batch.
type Store interface {
	// List returns every coupon row in no particular order.
	List(ctx context.Context) ([]AdminCoupon, error)
	// Find returns the row with the given id, or found=false.
	Find(ctx context.Context, id int64) (*AdminCoupon, bool, error)
	// Create inserts one row and returns it with its assigned id. The service
	// supplies the full row (including Received=0, Used=0 and CreatedAt); the
	// adapter owns the id assignment.
	Create(ctx context.Context, c AdminCoupon) (*AdminCoupon, error)
	// Save rewrites the settable columns for id (name, type, value, min_price,
	// scene, target, total, per_user, start_at, end_at, status) and returns the
	// refreshed full row. received, used and created_at are server-maintained
	// and must NOT be overwritten. A missing id surfaces ErrAdminNotFound.
	Save(ctx context.Context, id int64, c AdminCoupon) (*AdminCoupon, error)
	// Delete atomically removes the coupon. The adapter must perform the
	// existence check, the coupon_user reference check and the delete in one
	// transaction (locking the coupon row with SELECT ... FOR UPDATE on MySQL so
	// concurrent admin writes serialize; SQLite strips the clause and serializes
	// writers through its own write lock), so two concurrent deletes of the same
	// row yield exactly one success and one not_found. It returns:
	//
	//	nil               — deleted;
	//	ErrAdminNotFound  — no such row (not_found takes priority over in_use);
	//	ErrCouponInUse    — referenced by coupon_user.
	Delete(ctx context.Context, id int64) error
	// DeleteMany physically deletes the given ids that are NOT referenced by
	// coupon_user, returning the number of rows actually deleted. Absent ids and
	// referenced ids are skipped (never orphaned). The service has already
	// deduplicated the ids.
	DeleteMany(ctx context.Context, ids []int64) (int, error)
}

// Service implements the D18 couponadmin slice on top of a Store. It owns
// validation, normalization, filter/sort/pagination and the reference-protection
// decision; the store owns persistence. The clock is injectable and defaults to
// time.Now.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService builds a coupon admin CRUD service over the given store with the
// default clock.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// List returns the admin coupon list ordered id desc, optionally narrowed by
// status/scene/type/validity and by a wd keyword over name (a literal substring
// match — the in-memory analogue of v11's escaped LIKE), paginated with a
// 1-indexed page and perPage. Total counts every matching row (not just the
// current page). A status outside {0,1}, a scene outside {all,recharge,vip}, a
// type outside {amount,discount}, a validity outside {active,expired} or a wd
// longer than 100 runes returns ErrAdminValidation (the v11 controller rejects
// those with validation_failed). The validity classification compares end_at
// against the service clock truncated to the second, mirroring v11's
// date('Y-m-d H:i:s') precision.
func (s *Service) List(ctx context.Context, f ListFilter, page, perPage int) ([]AdminCoupon, int, error) {
	if f.Status != nil && *f.Status != StatusDisabled && *f.Status != StatusEnabled {
		return nil, 0, ErrAdminValidation
	}
	if f.Scene != "" && !validScene(f.Scene) {
		return nil, 0, ErrAdminValidation
	}
	if f.Type != "" && f.Type != coupon.TypeAmount && f.Type != coupon.TypeDiscount {
		return nil, 0, ErrAdminValidation
	}
	if f.Validity != "" && f.Validity != validityActive && f.Validity != validityExpired {
		return nil, 0, ErrAdminValidation
	}
	if utf8.RuneCountInString(f.WD) > wdMaxLength {
		return nil, 0, ErrAdminValidation
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, 0, err
	}

	now := s.now().Truncate(time.Second)
	filtered := make([]AdminCoupon, 0, len(rows))
	for _, c := range rows {
		if f.Status != nil && c.Status != *f.Status {
			continue
		}
		if f.Scene != "" && c.Scene != f.Scene {
			continue
		}
		if f.Type != "" && c.Type != f.Type {
			continue
		}
		switch f.Validity {
		case validityActive:
			// end_at IS NULL OR end_at >= now.
			if c.EndAt != nil && c.EndAt.Before(now) {
				continue
			}
		case validityExpired:
			// end_at IS NOT NULL AND end_at < now.
			if c.EndAt == nil || !c.EndAt.Before(now) {
				continue
			}
		}
		if f.WD != "" && !strings.Contains(c.Name, f.WD) {
			continue
		}
		filtered = append(filtered, c)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID > filtered[j].ID })

	return paginate(filtered, page, perPage), len(filtered), nil
}

// Detail returns the coupon row with the given id, or ErrAdminNotFound
// (not_found, 404) when it does not exist. v11 has no GET /admin/coupons/:id
// route (its admin list is flat); this method exists for the admin UI
// edit-form read and future wiring.
func (s *Service) Detail(ctx context.Context, id int64) (*AdminCoupon, error) {
	c, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}
	return c, nil
}

// Create validates and normalizes the input and inserts a coupon row with
// Received/Used forced to 0, PerUser forced to 1 and CreatedAt set to the
// current clock (v11 normalize + create). A violation returns ErrAdminValidation
// (validation_failed, 422); the HTTP adapter maps a successful Create to 201.
func (s *Service) Create(ctx context.Context, in WriteInput) (*AdminCoupon, error) {
	row, err := normalizeWrite(in)
	if err != nil {
		return nil, err
	}
	row.Received = 0
	row.Used = 0
	row.CreatedAt = s.now().Format(datetimeLayout)
	return s.store.Create(ctx, row)
}

// Update validates the input and rewrites the settable columns for id
// (whole-row replacement). received/used/created_at are preserved by the store.
// An invalid input returns ErrAdminValidation (422) before the existence check,
// mirroring the sibling slices; an unknown id with a valid payload returns
// ErrAdminNotFound (404).
func (s *Service) Update(ctx context.Context, id int64, in WriteInput) (*AdminCoupon, error) {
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

// Delete removes a coupon row by delegating to the store's atomic Delete. The
// store performs the existence check (ErrAdminNotFound) and the coupon_user
// reference check (ErrCouponInUse, coupon_in_use) and the delete in one unit of
// work; a missing id surfaces not_found, never in_use.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// DeleteMany physically deletes the given ids that are not referenced by
// coupon_user, returning the count actually deleted (absent ids and referenced
// ids are skipped), mirroring v11 CouponService::deleteMany's count semantics
// with the reference-protection rule the task contract requires. The ids are
// deduplicated first (v11 array_unique); an empty or all-absent/all-referenced
// set returns 0.
func (s *Service) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	return s.store.DeleteMany(ctx, dedupeIDs(ids))
}

// normalizeWrite validates the v11 CouponWriteValidate + write-side
// assertBusinessRules rules and produces the normalized row (per_user hardcoded
// to 1, min_price/scene defaults applied, start_at/end_at parsed or nil, status
// default 1, received/used/created_at left zero for the caller). The
// type/value/scene/start_at<end_at rules are delegated to coupon.Validate so
// the shared window+threshold gate is reused, not re-implemented.
func normalizeWrite(in WriteInput) (AdminCoupon, error) {
	if in.Name == "" || utf8.RuneCountInString(in.Name) > nameMaxLength {
		return AdminCoupon{}, ErrAdminValidation
	}

	minPrice := in.MinPrice
	if minPrice == "" {
		minPrice = "0.00"
	} else if !validNonNegativeDecimal(minPrice) {
		return AdminCoupon{}, ErrAdminValidation
	}

	scene := in.Scene
	if scene == "" {
		scene = coupon.SceneAll
	}

	startAt, ok := nullableDatetime(in.StartAt)
	if !ok {
		return AdminCoupon{}, ErrAdminValidation
	}
	endAt, ok := nullableDatetime(in.EndAt)
	if !ok {
		return AdminCoupon{}, ErrAdminValidation
	}

	if in.Total < 0 {
		return AdminCoupon{}, ErrAdminValidation
	}
	if in.Status != nil && *in.Status != StatusDisabled && *in.Status != StatusEnabled {
		return AdminCoupon{}, ErrAdminValidation
	}

	// Shared write-side window + threshold gate: type ∈ {amount,discount},
	// amount value>0, discount 0<ratio<1, scene ∈ {all,recharge,vip},
	// start_at < end_at (when both set).
	if err := coupon.Validate(&coupon.Coupon{
		Type:    in.Type,
		Value:   in.Value,
		Scene:   scene,
		StartAt: startAt,
		EndAt:   endAt,
	}); err != nil {
		return AdminCoupon{}, ErrAdminValidation
	}

	if err := validateTarget(scene, in.Target); err != nil {
		return AdminCoupon{}, err
	}

	status := StatusEnabled
	if in.Status != nil {
		status = *in.Status
	}

	return AdminCoupon{
		Name:     in.Name,
		Type:     in.Type,
		Value:    in.Value,
		MinPrice: minPrice,
		Scene:    scene,
		Target:   in.Target,
		Total:    in.Total,
		PerUser:  1, // v11 normalize hardcodes per_user=1 (issue #823)
		StartAt:  startAt,
		EndAt:    endAt,
		Status:   status,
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

// validNonNegativeDecimal reports whether s is a well-formed non-negative
// decimal string ("0", "0.00", "50", "100.00"), mirroring v11
// `min_price => 'float|egt:0'`. It rejects empty, negative and malformed input.
func validNonNegativeDecimal(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' {
		s = s[1:]
	}
	if s == "" || s[0] == '-' {
		return false
	}
	intPart := s
	frac := ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart = s[:i]
		frac = s[i+1:]
		if frac == "" {
			return false
		}
	}
	if intPart == "" || !allDigits(intPart) || (frac != "" && !allDigits(frac)) {
		return false
	}
	return true
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// validateTarget enforces the field-level target shape of v11
// assertBusinessRules. The cross-domain existence checks (PaymentDriverRegistry
// for scene=recharge, user_group for scene=vip groups) are left to the
// integrator. "" (unlimited/null) passes. scene=recharge requires a JSON array;
// scene=vip requires a JSON object whose keys are a subset of {groups,longs}
// with groups an array of integers ≥3 and longs an array of
// day/week/month/year; scene=all accepts any well-formed JSON (v11 stores it
// untouched).
func validateTarget(scene, target string) error {
	if target == "" {
		return nil
	}
	switch scene {
	case coupon.SceneVIP:
		return validateVipTarget(target)
	case coupon.SceneRecharge:
		var list []json.RawMessage
		if err := json.Unmarshal([]byte(target), &list); err != nil || list == nil {
			return ErrAdminValidation
		}
		return nil
	default:
		if !json.Valid([]byte(target)) {
			return ErrAdminValidation
		}
		return nil
	}
}

// validateVipTarget mirrors v11 CouponService::assertValidVipTarget (field-level):
// the decoded value must be an object, only the keys "groups"/"longs" may
// appear, groups (when present) must be an array of JSON integers ≥3, and longs
// (when present) must be an array of strings from day/week/month/year. The
// user_group existence check for the groups is cross-domain and left to the
// integrator.
func validateVipTarget(target string) error {
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(target), &decoded); err != nil || decoded == nil {
		return ErrAdminValidation
	}
	for k := range decoded {
		if k != "groups" && k != "longs" {
			return ErrAdminValidation
		}
	}
	if raw, ok := decoded["groups"]; ok {
		var groups []json.RawMessage
		if json.Unmarshal(raw, &groups) != nil || groups == nil {
			return ErrAdminValidation
		}
		for _, g := range groups {
			if !jsonIntAtLeast(g, minTargetGroupID) {
				return ErrAdminValidation
			}
		}
	}
	if raw, ok := decoded["longs"]; ok {
		var longs []string
		if json.Unmarshal(raw, &longs) != nil || longs == nil {
			return ErrAdminValidation
		}
		for _, d := range longs {
			if !vipLongWhitelist[d] {
				return ErrAdminValidation
			}
		}
	}
	return nil
}

// jsonIntAtLeast reports whether raw is a JSON number that parses to an integer
// ≥ min. A JSON string ("3"), bool, null, object/array or a non-integer number
// (3.0, 3e2) is rejected — mirroring v11's is_int() + >= bound, which accepts
// only a bare JSON integer.
func jsonIntAtLeast(raw json.RawMessage, min int64) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return false
	}
	if s[0] != '-' && (s[0] < '0' || s[0] > '9') {
		return false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return false
	}
	return n >= min
}

// validScene reports whether scene is one of all/recharge/vip.
func validScene(scene string) bool {
	switch scene {
	case coupon.SceneAll, coupon.SceneRecharge, coupon.SceneVIP:
		return true
	default:
		return false
	}
}

// dedupeIDs removes duplicate ids while preserving first-occurrence order,
// mirroring v11 CouponService::deleteMany's array_unique.
func dedupeIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// paginate slices rows for a 1-indexed page of perPage items. A page past the
// end returns an empty (non-nil) slice; page or perPage below 1 also return an
// empty slice. A (page, perPage) whose offset would overflow int returns an
// empty slice rather than panicking or mis-slicing.
func paginate(rows []AdminCoupon, page, perPage int) []AdminCoupon {
	if page < 1 || perPage < 1 {
		return []AdminCoupon{}
	}
	if page-1 > maxInt/perPage {
		return []AdminCoupon{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []AdminCoupon{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
