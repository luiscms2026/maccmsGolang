// Package admin implements the D08 「后台会员与会员组管理」 slice of the
// member domain (v11 AdminUserService for /admin/users and UserGroupService for
// /admin/user-groups, app/common/service/AdminUserService.php and
// app/common/service/UserGroupService.php).
//
// It owns exactly the backend management decisions:
//
//   - 会员列表/详情 (List / Detail): paged list with the v11 filter set
//     (name / nick_name / status / group_id / vip_end range / created range),
//     and the detail envelope (summary + group_ids + primary_group_id +
//     effective_group_ids). Responses never contain the password column.
//   - 建号 (Create): name + password required, optional basic-profile fields,
//     status defaults to 1 (正常), and the uk_name unique index is the last
//     line of defence against concurrent duplicates (user_name_duplicate).
//   - 改状态 (UpdateStatus / BatchStatus): 0 待激活 / 1 正常 / 2 封禁.
//     Banning (status=2) invalidates every live token of the member; the same
//     side effect runs on reset-password and batch-delete (v11
//     invalidateAllTokens, a security-critical step that must not be silently
//     swallowed).
//   - 分配组 (UpdateGroups): full replacement of user_group_map rows with
//     ordered sort (primary group first), optional vip_end_at write, the guest
//     group (id=1) and disabled/absent groups rejected (user_group_invalid),
//     and the paid-group boundary — a paid group (id>2) requires an effective
//     vip_end_at strictly in the future, else user_vip_end_at_must_future
//     (delegated to member/groups.RequireFutureVIPEndAt).
//   - 重置密码 (ResetPassword): PasswordPolicy strength + bcrypt hash +
//     invalidate all tokens (admin reset never checks the old password).
//   - 批量物理删除 (BatchDelete): v10 User::del semantics — absent ids are
//     skipped, existing ids are physically deleted together with their
//     user_group_map rows (so the user_group_in_use check never blocks on a
//     deleted member); no financial-footprint guard (2026-09-25 裁定).
//
// The 会员组 CRUD (UserGroupService list/detail/create/update/delete with the
// user_group_protected / user_group_in_use deletion protection) lives in
// groups.go of this package. Out of scope here: 编辑基础资料 (v11 19S
// updateProfile), 行为记录列表与批量删 (user_record, a separate owner), the
// user_profile read, the Valkey user_group definition cache invalidation, and
// the HTTP adapters / permission registration / menu wiring — those are the
// integrator's wiring-phase jobs.
//
// Persistence is expressed through the MemberStore / GroupStore interfaces; a
// GORM adapter implements them in production (store/gorm.go) over the v11
// user / user_group / user_group_map tables, while MemoryStore backs tests and
// local development. The clock is injectable and defaults to time.Now. Tests
// run with synthetic data only; no database, network or real data is involved.
package admin

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// Account status values of a member (v11 user.status, tinyint unsigned). They
// match the values used by the sibling member slices.
const (
	StatusPending uint8 = 0 // 待激活
	StatusActive  uint8 = 1 // 正常
	StatusBanned  uint8 = 2 // 封禁
)

// StatusBannedValue is the status value that must additionally invalidate all
// live tokens (v11 AdminUserService::STATUS_BANNED).
const StatusBannedValue = uint8(StatusBanned)

// DateTimeLayout is v11's second-precision SQL datetime layout for the
// vip_end_at / created_at / updated_at string columns.
const DateTimeLayout = "2006-01-02 15:04:05"

// Permission points consumed by this slice, mirroring v11
// app/admin/route/route.php (the admin user and user-group routes). The read /
// manage two-tier granularity matches the v11 permission annotations.
const (
	PermUserRead   = "user.read"
	PermUserManage = "user.manage"
	PermUserEdit   = "user.edit"
	PermUserStatus = "user.status"
	PermUserDelete = "user.delete"

	PermUserGroupRead   = "user_group.read"
	PermUserGroupManage = "user_group.manage"
	PermUserGroupEdit   = "user_group.edit"
	PermUserGroupDelete = "user_group.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the admin member and member-group endpoints. The integrator appends these
// to permissions.DefaultCatalog() (server/service/cmsadmin/permissions/catalog.go)
// to register the points; until then the points exist only as this contract and
// no role can be granted them. The returned slice is freshly allocated; callers
// must not share it across mutation. This package never mutates the shared
// catalog, menus, routes or the DefaultCatalog seed.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermUserRead,
			Group: "user",
			Actions: []permissions.Action{
				{Path: "/admin/users", Method: "GET"},
				{Path: "/admin/users/:id", Method: "GET"},
			},
		},
		{
			Name:  PermUserManage,
			Group: "user",
			Actions: []permissions.Action{
				{Path: "/admin/users", Method: "POST"},
				{Path: "/admin/users/:id", Method: "PUT"},
				{Path: "/admin/users/:id/groups", Method: "PUT"},
				{Path: "/admin/users/:id/password", Method: "PUT"},
			},
		},
		{
			Name:  PermUserEdit,
			Group: "user",
			Actions: []permissions.Action{
				{Path: "/admin/users", Method: "POST"},
				{Path: "/admin/users/:id", Method: "PUT"},
				{Path: "/admin/users/:id/groups", Method: "PUT"},
				{Path: "/admin/users/:id/password", Method: "PUT"},
			},
		},
		{
			Name:  PermUserStatus,
			Group: "user",
			Actions: []permissions.Action{
				{Path: "/admin/users/:id/status", Method: "PUT"},
				{Path: "/admin/users/batch-status", Method: "PUT"},
			},
		},
		{
			Name:  PermUserDelete,
			Group: "user",
			Actions: []permissions.Action{
				{Path: "/admin/users", Method: "DELETE"},
			},
		},
		{
			Name:  PermUserGroupRead,
			Group: "user_group",
			Actions: []permissions.Action{
				{Path: "/admin/user-groups", Method: "GET"},
				{Path: "/admin/user-groups/:id", Method: "GET"},
			},
		},
		{
			Name:  PermUserGroupManage,
			Group: "user_group",
			Actions: []permissions.Action{
				{Path: "/admin/user-groups", Method: "POST"},
				{Path: "/admin/user-groups/:id", Method: "PUT"},
				{Path: "/admin/user-groups/:id", Method: "DELETE"},
			},
		},
		{
			Name:  PermUserGroupEdit,
			Group: "user_group",
			Actions: []permissions.Action{
				{Path: "/admin/user-groups", Method: "POST"},
				{Path: "/admin/user-groups/:id", Method: "PUT"},
			},
		},
		{
			Name:  PermUserGroupDelete,
			Group: "user_group",
			Actions: []permissions.Action{
				{Path: "/admin/user-groups/:id", Method: "DELETE"},
			},
		},
	}
}

// Machine codes returned by this slice. not_found / validation_failed /
// user_name_duplicate / password_too_weak are shared v11 ErrorCode strings.
// user_group_invalid / user_group_protected / user_group_in_use are the v11
// member-group codes. user_vip_end_at_must_future is owned by member/groups
// (groups.CodeVIPEndAtMustFuture) and reused here rather than duplicated.
const (
	CodeNotFound           = "not_found"
	CodeValidation         = "validation_failed"
	CodeUserNameDuplicate  = "user_name_duplicate"
	CodePasswordTooWeak    = "password_too_weak"
	CodeUserGroupInvalid   = "user_group_invalid"
	CodeUserGroupProtected = "user_group_protected"
	CodeUserGroupInUse     = "user_group_in_use"

	// CodeVIPEndAtMustFuture is the paid-group boundary code, re-exported from
	// member/groups (single source of truth: groups.CodeVIPEndAtMustFuture).
	CodeVIPEndAtMustFuture = groups.CodeVIPEndAtMustFuture
)

// AdminError is a structured admin failure carrying a v11 machine code (and,
// optionally, the offending field) so the HTTP adapter maps it 1:1.
type AdminError struct {
	Code  string
	Field string
}

func (e *AdminError) Error() string {
	if e.Field != "" {
		return e.Code + ":" + e.Field
	}
	return e.Code
}

// Sentinel errors for the admin slice, mapped from v11 machine codes.
var (
	// ErrNotFound mirrors v11 `not_found` (404).
	ErrNotFound = &AdminError{Code: CodeNotFound}
	// ErrValidation mirrors v11 `validation_failed` (422).
	ErrValidation = &AdminError{Code: CodeValidation}
	// ErrUserNameDuplicate mirrors v11 `user_name_duplicate` (422).
	ErrUserNameDuplicate = &AdminError{Code: CodeUserNameDuplicate}
	// ErrPasswordTooWeak mirrors v11 `password_too_weak` (422).
	ErrPasswordTooWeak = &AdminError{Code: CodePasswordTooWeak}
	// ErrUserGroupInvalid mirrors v11 `user_group_invalid` (422): the guest
	// group (id=1) is assigned, or a submitted group id is absent/disabled.
	ErrUserGroupInvalid = &AdminError{Code: CodeUserGroupInvalid}
	// ErrUserGroupProtected mirrors v11 `user_group_protected` (422): deleting
	// (or disabling, on the group slice) a protected id (1 游客 / 2 默认会员).
	ErrUserGroupProtected = &AdminError{Code: CodeUserGroupProtected}
	// ErrUserGroupInUse mirrors v11 `user_group_in_use` (422): the group is
	// still referenced by user_group_map.
	ErrUserGroupInUse = &AdminError{Code: CodeUserGroupInUse}
)

// Code returns the v11 machine code of err, or "" when err is not one of this
// slice's errors. It is the assertion hook for tests and HTTP adapters. It also
// recognizes member/groups.ErrVIPEndAtMustFuture (the paid-group boundary this
// slice delegates to member/groups), so callers get a single Code entry point.
func Code(err error) string {
	var ae *AdminError
	if errors.As(err, &ae) {
		return ae.Code
	}
	if errors.Is(err, groups.ErrVIPEndAtMustFuture) {
		return groups.CodeVIPEndAtMustFuture
	}
	return ""
}

// User is the member row this slice manages (v11 AdminUserService::USER_FIELDS,
// which deliberately excludes the password column). A GORM adapter maps the
// `user` table rows onto it.
type User struct {
	ID          uint32
	Name        string
	NickName    string
	QQ          string
	Email       string
	Phone       string
	Status      uint8
	Points      uint32
	PointsFroze uint32
	VipEndAt    *time.Time // nil = NULL
	PID         uint32
	PID2        uint32
	PID3        uint32
	InviteCode  string
	InviteCount uint32
	LoginCount  uint32
	LoginAt     *time.Time
	LastLoginAt *time.Time
	CreatedAt   string
	UpdatedAt   string
}

// MappedGroup is one user_group_map row as consumed by the admin slice. Sort is
// the v11 `sort` column (0 = primary group).
type MappedGroup struct {
	GroupID uint16
	Sort    uint16
}

// NewUser is the row the service assembles for MemberStore.Create. Password is
// the already-hashed value (bcrypt); it is stored but never read back by this
// slice (v11 never reads the password column in the admin path).
type NewUser struct {
	Name      string
	Password  string
	NickName  string
	QQ        string
	Email     string
	Phone     string
	Status    uint8
	Portrait  string
	Question  string
	Answer    string
	CreatedAt string
	UpdatedAt string
}

// UserSummary is one list item (v11 AdminUserService::list formatSummary +
// effective_group_ids).
type UserSummary struct {
	User
	GroupIDs          []uint16
	EffectiveGroupIDs []uint16
}

// UserDetail is the GET detail envelope (v11 AdminUserService::detail:
// formatSummary + primary_group_id + effective_group_ids). The user_profile
// read is out of scope for this slice.
type UserDetail struct {
	User
	GroupIDs          []uint16
	PrimaryGroupID    uint16
	EffectiveGroupIDs []uint16
}

// ListFilter is the validated `GET /admin/users` filter set. Nil fields are
// "not submitted". Status must be in {0,1,2}; GroupID is a user_group.id; the
// vip/created ranges are half-open [from, to] date boundaries.
type ListFilter struct {
	Name        *string
	NickName    *string
	Status      *int
	GroupID     *uint16
	VipEndFrom  *time.Time
	VipEndTo    *time.Time
	CreatedFrom *time.Time
	CreatedTo   *time.Time
}

// CreateInput is the validated `POST /admin/users` payload. Name and Password
// are required; the remaining fields are optional (absent → empty string).
// Status is optional and defaults to StatusActive (1).
type CreateInput struct {
	Name     string
	Password string
	NickName string
	QQ       string
	Email    string
	Phone    string
	Status   *uint8 // nil = StatusActive
	Portrait string
	Question string
	Answer   string
}

// NullableTime is a tri-state time field mirroring v11's `vip_end_at` write
// semantics: a nil *NullableTime means "not submitted" (leave the column
// unchanged); a non-nil value with Set=false means "explicit null" (clear the
// column); Set=true carries the parsed second-precision value.
type NullableTime struct {
	Set  bool
	Time time.Time
}

// GroupsInput is the `PUT /admin/users/{id}/groups` payload. GroupIDs is
// required and fully replaces the user's user_group_map rows; PrimaryGroupID
// must be one of GroupIDs when set (defaults to GroupIDs[0] when GroupIDs is
// non-empty); VipEndAt is optional (nil = unchanged).
type GroupsInput struct {
	GroupIDs       []uint16
	PrimaryGroupID *uint16
	VipEndAt       *NullableTime
}

// PasswordHasher produces the stored bcrypt hash (v11 password_hash(..., PASSWORD_DEFAULT)).
type PasswordHasher interface {
	Hash(password string) string
}

// TokenInvalidator invalidates all live tokens of a member (v11
// UserAuthService::invalidateAllTokens). Banning / reset-password /
// batch-delete must call it; a failure is a security incident and is propagated
// verbatim, never swallowed.
type TokenInvalidator interface {
	InvalidateAllTokens(ctx context.Context, userID uint32) error
}

// InviteCodeAssigner assigns an invite code to a newly created member (v11
// UserInviteService::assignCode). A nil implementation is a no-op; the
// production adapter wires the invite slice.
type InviteCodeAssigner interface {
	AssignCode(ctx context.Context, userID uint32) error
}

// MemberStore is the persistence boundary for the member admin slice. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
type MemberStore interface {
	// List returns every member row (password excluded) for the service to
	// filter, sort and paginate. The GORM adapter may push the filters down
	// later; the service owns the filter rules so they stay testable.
	List(ctx context.Context) ([]User, error)

	// MappedGroups returns each user's user_group_map rows ordered by sort ASC
	// (then group_id ASC for determinism), keyed by user_id. Absent users have
	// no entry.
	MappedGroups(ctx context.Context, userIDs []uint32) (map[uint32][]MappedGroup, error)

	// Find returns the member with the given id, or found=false when absent.
	Find(ctx context.Context, id uint32) (*User, bool, error)

	// Create inserts a member and returns it with its assigned id. A name
	// collision on uk_name must return ErrUserNameDuplicate (the unique index
	// is the last line of defence, v11 maps MySQL 1062 to user_name_duplicate).
	Create(ctx context.Context, u NewUser) (*User, error)

	// UpdateStatus writes the status column (+ updated_at). Banning is the
	// service's concern (token invalidation); the adapter only persists.
	UpdateStatus(ctx context.Context, id uint32, status uint8) error

	// NameTakenExcluding reports whether name is already used by a member
	// other than excludeID (v11 updateProfile's self-excluded uk_name check).
	NameTakenExcluding(ctx context.Context, name string, excludeID uint32) (bool, error)

	// UpdateProfile writes the profile fields (+ updated_at) onto the row.
	// A name collision is the store's uk_name concern (ErrUserNameDuplicate).
	UpdateProfile(ctx context.Context, id uint32, p ProfileFields) error

	// SetGroups atomically replaces the user's user_group_map rows with the
	// ordered groups (sort 0..n-1) and, when setVIP, writes vip_end_at
	// (nil = NULL) on the user row. v11 does both in one transaction.
	SetGroups(ctx context.Context, id uint32, groups []MappedGroup, vipEndAt *time.Time, setVIP bool) error

	// SetPassword rewrites the password hash (+ updated_at).
	SetPassword(ctx context.Context, id uint32, hash string) error

	// DeleteBatch physically deletes the given users and their user_group_map
	// rows, returning the count actually deleted (absent ids are skipped).
	DeleteBatch(ctx context.Context, ids []uint32) (int, error)

	// ActiveGroupIDs returns the subset of the given group ids that exist in
	// user_group with status=1, backing updateGroups's existence/activity check.
	ActiveGroupIDs(ctx context.Context, ids []uint16) (map[uint16]bool, error)
}

// Service implements the D08 admin member slice on top of a MemberStore. The
// clock is injectable and defaults to time.Now.
type Service struct {
	store  MemberStore
	hasher PasswordHasher
	tokens TokenInvalidator
	invite InviteCodeAssigner
	now    func() time.Time
}

// Deps bundles the injectable side-effect dependencies. Any nil dependency
// falls back to a safe default: a nil hasher uses bcrypt.DefaultCost, a nil
// token invalidator fails every invalidation (fail-closed, surfaced verbatim),
// a nil invite assigner is a no-op. now defaults to time.Now.
type Deps struct {
	Hasher PasswordHasher
	Tokens TokenInvalidator
	Invite InviteCodeAssigner
	Now    func() time.Time
}

// New returns a member-admin Service backed by store. A nil store fails every
// operation (the zero configuration never grants a write or a read).
func New(store MemberStore, deps Deps) *Service {
	if deps.Hasher == nil {
		deps.Hasher = bcryptHasher{}
	}
	if deps.Tokens == nil {
		deps.Tokens = failClosedInvalidator{}
	}
	if deps.Invite == nil {
		deps.Invite = noopAssigner{}
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &Service{
		store:  store,
		hasher: deps.Hasher,
		tokens: deps.Tokens,
		invite: deps.Invite,
		now:    deps.Now,
	}
}

// List returns the members matching filter, ordered id DESC (v11
// `order('id', 'desc')`), paginated 1-indexed. Total counts every matching row,
// not just the page. A status outside {0,1,2}, or a vip/created range with
// from > to, returns ErrValidation. An out-of-range page yields an empty
// (non-nil) items slice.
func (s *Service) List(ctx context.Context, filter ListFilter, page, perPage int) ([]UserSummary, int, error) {
	if filter.Status != nil && *filter.Status != int(StatusPending) && *filter.Status != int(StatusActive) && *filter.Status != int(StatusBanned) {
		return nil, 0, ErrValidation
	}
	if filter.VipEndFrom != nil && filter.VipEndTo != nil && filter.VipEndFrom.After(*filter.VipEndTo) {
		return nil, 0, ErrValidation
	}
	if filter.CreatedFrom != nil && filter.CreatedTo != nil && filter.CreatedFrom.After(*filter.CreatedTo) {
		return nil, 0, ErrValidation
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, 0, err
	}

	// Apply the name/nick_name/status/date filters in Go so the rules live in
	// one place (the service) and are directly testable.
	matched := make([]User, 0, len(rows))
	for _, u := range rows {
		if !matchUser(u, filter) {
			continue
		}
		matched = append(matched, u)
	}

	// group_id filter: keep only users holding that mapping (v11 resolves the
	// user ids via a user_group_map subquery).
	if filter.GroupID != nil {
		ids := make([]uint32, 0, len(matched))
		for _, u := range matched {
			ids = append(ids, u.ID)
		}
		mapped, err := s.store.MappedGroups(ctx, ids)
		if err != nil {
			return nil, 0, err
		}
		filtered := make([]User, 0, len(matched))
		for _, u := range matched {
			for _, m := range mapped[u.ID] {
				if m.GroupID == *filter.GroupID {
					filtered = append(filtered, u)
					break
				}
			}
		}
		matched = filtered
	}

	total := len(matched)

	// v11 `order('id', 'desc')`.
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].ID > matched[j].ID })

	pageRows := paginate(matched, page, perPage)

	// Enrich the current page with group ids + effective group ids.
	ids := make([]uint32, 0, len(pageRows))
	for _, u := range pageRows {
		ids = append(ids, u.ID)
	}
	mapped, err := s.store.MappedGroups(ctx, ids)
	if err != nil {
		return nil, 0, err
	}

	items := make([]UserSummary, 0, len(pageRows))
	for _, u := range pageRows {
		mg := mapped[u.ID]
		groupIDs := groupIDsOf(mg)
		items = append(items, UserSummary{
			User:              u,
			GroupIDs:          groupIDs,
			EffectiveGroupIDs: vip.EffectiveGroupIDs(u.ID, groupIDs, u.VipEndAt, s.now()),
		})
	}
	return items, total, nil
}

// Detail returns the member envelope: summary + group_ids + primary_group_id +
// effective_group_ids. An unknown id returns ErrNotFound (not_found, 404).
func (s *Service) Detail(ctx context.Context, id uint32) (*UserDetail, error) {
	u, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return s.buildDetail(ctx, u)
}

// Create inserts a new member (name + password required; optional
// basic-profile fields; status defaults to 1) and returns its detail. A name
// collision returns ErrUserNameDuplicate; a weak password returns
// ErrPasswordTooWeak; a format violation returns ErrValidation.
func (s *Service) Create(ctx context.Context, in CreateInput) (*UserDetail, error) {
	name, err := assertGuardedName(in.Name)
	if err != nil {
		return nil, err
	}
	if !passwordPolicyValid(in.Password) {
		return nil, ErrPasswordTooWeak
	}

	status := StatusActive
	if in.Status != nil {
		if *in.Status != StatusPending && *in.Status != StatusActive && *in.Status != StatusBanned {
			return nil, ErrValidation
		}
		status = *in.Status
	}

	nickName, err := assertNickName(in.NickName)
	if err != nil {
		return nil, err
	}
	qq, err := assertDigits(in.QQ, 5, 15)
	if err != nil {
		return nil, err
	}
	email, err := assertEmail(in.Email)
	if err != nil {
		return nil, err
	}
	phone, err := assertDigits(in.Phone, 5, 20)
	if err != nil {
		return nil, err
	}
	portrait, err := assertText255(in.Portrait)
	if err != nil {
		return nil, err
	}
	question, err := assertText255(in.Question)
	if err != nil {
		return nil, err
	}
	answer, err := assertText255(in.Answer)
	if err != nil {
		return nil, err
	}

	now := s.now().Format(DateTimeLayout)
	created, err := s.store.Create(ctx, NewUser{
		Name:      name,
		Password:  s.hasher.Hash(in.Password),
		NickName:  nickName,
		QQ:        qq,
		Email:     email,
		Phone:     phone,
		Status:    status,
		Portrait:  portrait,
		Question:  question,
		Answer:    answer,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return nil, err
	}

	if err := s.invite.AssignCode(ctx, created.ID); err != nil {
		return nil, err
	}

	return s.Detail(ctx, created.ID)
}

// UpdateStatus changes a single member's status. Banning (status=2) also
// invalidates every live token. An unknown id returns ErrNotFound; a status
// outside {0,1,2} returns ErrValidation.
func (s *Service) UpdateStatus(ctx context.Context, id uint32, status uint8) (*UserDetail, error) {
	if status != StatusPending && status != StatusActive && status != StatusBanned {
		return nil, ErrValidation
	}
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	if err := s.applyStatus(ctx, id, status); err != nil {
		return nil, err
	}
	return s.Detail(ctx, id)
}

// BatchStatus changes the status of many members at once, reusing the same
// applyStatus rule as UpdateStatus. Absent ids are skipped (no error); the
// returned count is the number of members actually affected. A status outside
// {0,1,2} returns ErrValidation.
func (s *Service) BatchStatus(ctx context.Context, ids []uint32, status uint8) (int, error) {
	if status != StatusPending && status != StatusActive && status != StatusBanned {
		return 0, ErrValidation
	}
	unique := dedupeUint32(ids)
	if len(unique) == 0 {
		return 0, nil
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return 0, err
	}
	existing := make(map[uint32]bool, len(rows))
	for _, u := range rows {
		existing[u.ID] = true
	}

	affected := 0
	for _, id := range unique {
		if !existing[id] {
			continue
		}
		if err := s.applyStatus(ctx, id, status); err != nil {
			return 0, err
		}
		affected++
	}
	return affected, nil
}

// applyStatus is the shared status write + ban token-invalidation path
// (v11 AdminUserService::applyStatus).
func (s *Service) applyStatus(ctx context.Context, id uint32, status uint8) error {
	if err := s.store.UpdateStatus(ctx, id, status); err != nil {
		return err
	}
	if status == StatusBanned {
		return s.tokens.InvalidateAllTokens(ctx, id)
	}
	return nil
}

// UpdateGroups fully replaces the member's group assignments and (optionally)
// vip_end_at. group_ids is required; every id must be a valid, active group and
// must not be the guest group (id=1), else ErrUserGroupInvalid. A paid group
// (id>2) requires an effective vip_end_at strictly in the future, else
// user_vip_end_at_must_future. An unknown member returns ErrNotFound.
func (s *Service) UpdateGroups(ctx context.Context, id uint32, in GroupsInput) (*UserDetail, error) {
	u, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}

	groupIDs, err := assertGroupIDs(in.GroupIDs)
	if err != nil {
		return nil, err
	}

	primaryGroupID, err := resolvePrimary(in.PrimaryGroupID, groupIDs)
	if err != nil {
		return nil, err
	}

	var vipEndAt *time.Time
	vipEndAtProvided := false
	if in.VipEndAt != nil {
		vipEndAtProvided = true
		if in.VipEndAt.Set {
			t := in.VipEndAt.Time
			vipEndAt = &t
		}
	}

	if len(groupIDs) > 0 {
		active, err := s.store.ActiveGroupIDs(ctx, groupIDs)
		if err != nil {
			return nil, err
		}
		for _, gid := range groupIDs {
			if gid == vip.GuestGroupID || !active[gid] {
				return nil, ErrUserGroupInvalid
			}
		}
	}

	// Paid-group boundary (v11 AdminUserService::updateGroups P2, issue #1355):
	// the effective vip_end_at is this request's value when provided, otherwise
	// the stored value; it must be non-nil and strictly future.
	if groups.HasPaidGroup(groupIDs) {
		effective := u.VipEndAt
		if vipEndAtProvided {
			effective = vipEndAt
		}
		if err := groups.RequireFutureVIPEndAt(groupIDs, effective, s.now()); err != nil {
			return nil, err
		}
	}

	ordered := orderGroups(primaryGroupID, groupIDs)
	if err := s.store.SetGroups(ctx, id, ordered, vipEndAt, vipEndAtProvided); err != nil {
		return nil, err
	}

	return s.Detail(ctx, id)
}

// ResetPassword validates the new password against the policy, rewrites the
// bcrypt hash, and invalidates every live token (admin reset never checks the
// old password). A weak password returns ErrPasswordTooWeak; an unknown member
// returns ErrNotFound.
func (s *Service) ResetPassword(ctx context.Context, id uint32, newPassword string) error {
	if !passwordPolicyValid(newPassword) {
		return ErrPasswordTooWeak
	}
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return err
	} else if !found {
		return ErrNotFound
	}

	if err := s.store.SetPassword(ctx, id, s.hasher.Hash(newPassword)); err != nil {
		return err
	}
	return s.tokens.InvalidateAllTokens(ctx, id)
}

// BatchDelete physically deletes the given members and their user_group_map
// rows (v10 User::del semantics: absent ids skipped, existing ids deleted, no
// financial-footprint guard — 2026-09-25 裁定). Returns the count actually
// deleted. Tokens of deleted members are invalidated.
func (s *Service) BatchDelete(ctx context.Context, ids []uint32) (int, error) {
	unique := dedupeUint32(ids)
	if len(unique) == 0 {
		return 0, nil
	}

	// Resolve the existing ids first (v11 whereIn('id', ...)->column('id'));
	// only existing members are deleted and only they get their tokens
	// invalidated.
	rows, err := s.store.List(ctx)
	if err != nil {
		return 0, err
	}
	existing := make(map[uint32]bool, len(rows))
	for _, u := range rows {
		existing[u.ID] = true
	}
	var existingIDs []uint32
	for _, id := range unique {
		if existing[id] {
			existingIDs = append(existingIDs, id)
		}
	}
	if len(existingIDs) == 0 {
		return 0, nil
	}

	deleted, err := s.store.DeleteBatch(ctx, existingIDs)
	if err != nil {
		return 0, err
	}
	for _, id := range existingIDs {
		if err := s.tokens.InvalidateAllTokens(ctx, id); err != nil {
			return 0, err
		}
	}
	return deleted, nil
}

// buildDetail assembles the detail envelope from an already-loaded user row.
func (s *Service) buildDetail(ctx context.Context, u *User) (*UserDetail, error) {
	mapped, err := s.store.MappedGroups(ctx, []uint32{u.ID})
	if err != nil {
		return nil, err
	}
	mg := mapped[u.ID]
	groupIDs := groupIDsOf(mg)
	primary := vip.PrimaryGroupID(u.ID, toVipMappings(mg), u.VipEndAt, s.now())
	return &UserDetail{
		User:              *u,
		GroupIDs:          groupIDs,
		PrimaryGroupID:    primary,
		EffectiveGroupIDs: vip.EffectiveGroupIDs(u.ID, groupIDs, u.VipEndAt, s.now()),
	}, nil
}

// --- pure helpers (tested directly) ---

func matchUser(u User, f ListFilter) bool {
	if f.Name != nil && !containsFold(u.Name, *f.Name) {
		return false
	}
	if f.NickName != nil && !containsFold(u.NickName, *f.NickName) {
		return false
	}
	if f.Status != nil && int(u.Status) != *f.Status {
		return false
	}
	if f.VipEndFrom != nil {
		if u.VipEndAt == nil || u.VipEndAt.Before(*f.VipEndFrom) {
			return false
		}
	}
	if f.VipEndTo != nil {
		if u.VipEndAt == nil || u.VipEndAt.After(*f.VipEndTo) {
			return false
		}
	}
	if f.CreatedFrom != nil && u.CreatedAt < f.CreatedFrom.Format(DateTimeLayout) {
		return false
	}
	if f.CreatedTo != nil && u.CreatedAt > f.CreatedTo.Format(DateTimeLayout) {
		return false
	}
	return true
}

// containsFold is a case-insensitive substring match for the name/nick_name
// LIKE filters (v11 whereLike). ASCII-only folding approximates utf8mb4_0900_ai_ci;
// the GORM adapter applies the SQL LOWER() form for exact parity.
func containsFold(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	return indexFold(haystack, needle) >= 0
}

func indexFold(haystack, needle string) int {
	if needle == "" {
		return 0
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if asciiEqualFold(haystack[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func groupIDsOf(mg []MappedGroup) []uint16 {
	if len(mg) == 0 {
		return nil
	}
	ids := make([]uint16, len(mg))
	for i, m := range mg {
		ids[i] = m.GroupID
	}
	return ids
}

func toVipMappings(mg []MappedGroup) []vip.Mapping {
	out := make([]vip.Mapping, len(mg))
	for i, m := range mg {
		out[i] = vip.Mapping{GroupID: m.GroupID, Sort: m.Sort}
	}
	return out
}

// assertGroupIDs mirrors v11 AdminUserService::assertGroupIds: a list of
// positive smallint ids (1..65535), no duplicates.
func assertGroupIDs(groupIDs []uint16) ([]uint16, error) {
	seen := make(map[uint16]bool, len(groupIDs))
	out := make([]uint16, 0, len(groupIDs))
	for _, gid := range groupIDs {
		if gid == 0 || seen[gid] {
			return nil, ErrValidation
		}
		seen[gid] = true
		out = append(out, gid)
	}
	return out, nil
}

// resolvePrimary returns the primary group id: an explicit value must be in
// groupIDs; when absent and groupIDs is non-empty, it defaults to groupIDs[0].
func resolvePrimary(primary *uint16, groupIDs []uint16) (*uint16, error) {
	if primary != nil {
		found := false
		for _, gid := range groupIDs {
			if gid == *primary {
				found = true
				break
			}
		}
		if !found {
			return nil, ErrValidation
		}
		return primary, nil
	}
	if len(groupIDs) == 0 {
		return nil, nil
	}
	p := groupIDs[0]
	return &p, nil
}

// orderGroups places the primary group first (sort 0) and the rest in
// submitted order (sort 1..n-1), mirroring v11's sort column semantics.
func orderGroups(primary *uint16, groupIDs []uint16) []MappedGroup {
	if len(groupIDs) == 0 {
		return nil
	}
	out := make([]MappedGroup, 0, len(groupIDs))
	if primary != nil {
		out = append(out, MappedGroup{GroupID: *primary, Sort: 0})
	}
	sort := uint16(1)
	for _, gid := range groupIDs {
		if primary != nil && gid == *primary {
			continue
		}
		out = append(out, MappedGroup{GroupID: gid, Sort: sort})
		sort++
	}
	return out
}

func dedupeUint32(ids []uint32) []uint32 {
	seen := make(map[uint32]bool, len(ids))
	out := make([]uint32, 0, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// paginate returns the 1-indexed page slice; an out-of-range or non-positive
// page/perPage yields an empty non-nil slice (mirroring the sibling slices).
func paginate[T any](rows []T, page, perPage int) []T {
	if page < 1 || perPage < 1 {
		return []T{}
	}
	if page-1 > maxInt/perPage {
		return []T{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []T{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

const maxInt = int(^uint(0) >> 1)

// bcryptHasher is the default production hasher: a real bcrypt hash at
// bcrypt.DefaultCost (v11 password_hash(..., PASSWORD_DEFAULT)). The
// PasswordHasher interface cannot return an error, so a hash failure (only
// possible for a >72-byte password, which passwordPolicyValid already rejects)
// yields "" — fail-closed, matching the auth slice's convention.
type bcryptHasher struct{}

func (bcryptHasher) Hash(password string) string {
	h, err := bcryptGenerate(password)
	if err != nil {
		return ""
	}
	return h
}

// failClosedInvalidator rejects every invalidation: a store/session backend
// failure must surface (fail-closed) rather than silently leave old tokens live.
type failClosedInvalidator struct{}

func (failClosedInvalidator) InvalidateAllTokens(context.Context, uint32) error {
	return errors.New("member/admin: token invalidator not wired")
}

// noopAssigner drops the invite-code assignment (v11 assignCode never fails the
// create; a nil dependency is a no-op for tests and dev).
type noopAssigner struct{}

func (noopAssigner) AssignCode(context.Context, uint32) error { return nil }
