package admin

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

// Protected group ids: 1 游客 (guest) and 2 默认会员 (default). v11 hard-codes
// these two ids across the access decision; deleting (or disabling) either is a
// breaking change — guests and unmapped members would resolve to "no such
// group" and every content action would be denied. They are protected with the
// single user_group_protected code (v11 UserGroupService::PROTECTED_IDS,
// "独立审核 P1": status=0 is the same breakage as delete).
var protectedGroupIDs = map[uint16]bool{1: true, 2: true}

// isProtectedID reports whether id is a protected group id.
func isProtectedID(id uint16) bool { return protectedGroupIDs[id] }

// maxTypeID mirrors user_group.type_rules / popedom element range
// (type.id is smallint unsigned).
const maxTypeID = 65535

// groupNameMaxLength mirrors v11 UserGroupService::NAME_MAX_LENGTH.
const groupNameMaxLength = 30

// TypeRule is one user_group.type_rules element: the wildcard `*` or a
// concrete type id. Its JSON form is `"*"` or a decimal integer (v11 stores
// type_rules as a JSON array mixing the wildcard string and numeric ids).
type TypeRule struct {
	TypeID   int
	Wildcard bool
}

// MarshalJSON encodes the rule as `"*"` or a decimal integer.
func (r TypeRule) MarshalJSON() ([]byte, error) {
	if r.Wildcard {
		return []byte(`"*"`), nil
	}
	return json.Marshal(r.TypeID)
}

// UnmarshalJSON decodes `"*"` (wildcard) or a decimal integer.
func (r *TypeRule) UnmarshalJSON(b []byte) error {
	if string(b) == `"*"` {
		r.Wildcard = true
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	r.TypeID = n
	return nil
}

// Group is the full user_group row this admin slice exposes: id / name /
// status / type_rules / popedom plus the two timestamps. The pricing / points
// columns (points_day/week/month/year/free, activity_points, points_exempt,
// activity_start_at/end_at) are the v11 19S additions and are out of scope for
// this slice (they belong to the points/trade owners); the GORM adapter maps
// only the columns this slice reads and writes.
//
// Popedom maps a top-level key (`*` or a decimal type id) to its per-column
// grants (column 1..5 -> granted), mirroring the v11 popedom JSON object.
type Group struct {
	ID        uint16
	Name      string
	Status    int
	TypeRules []TypeRule
	Popedom   map[string]map[int]bool
	CreatedAt string
	UpdatedAt string
}

// GroupWrite carries the create/update payload. Nil fields are "not
// submitted": Create applies the v11 defaults (name required, status 1, empty
// type_rules/popedom), Update leaves nil fields unchanged. A non-nil empty
// slice/map means "submitted empty".
type GroupWrite struct {
	Name      *string
	Status    *int
	TypeRules *[]TypeRule
	Popedom   *map[string]map[int]bool
}

// empty reports whether no field is submitted.
func (in GroupWrite) empty() bool {
	return in.Name == nil && in.Status == nil && in.TypeRules == nil && in.Popedom == nil
}

// GroupStore is the persistence boundary for the member-group CRUD. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
// The method names carry a Group suffix so a single concrete store can also
// implement MemberStore (whose List/Find/Create have different signatures).
type GroupStore interface {
	// ListGroups returns every group row in no particular order; the service
	// applies the id-ascending order and pagination.
	ListGroups(ctx context.Context) ([]Group, error)
	// FindGroup returns the group with the given id, or found=false when absent.
	FindGroup(ctx context.Context, id uint16) (*Group, bool, error)
	// CreateGroup inserts one group row (ID 0) and returns it with its assigned id.
	CreateGroup(ctx context.Context, g Group) (*Group, error)
	// SaveGroup rewrites the full group row for id and returns the refreshed
	// row. The service pre-checks existence via FindGroup; a missing id is a
	// data race the adapter surfaces as ErrNotFound. The adapter must not treat
	// a zero-RowsAffected update as a miss (MySQL without CLIENT_FOUND_ROWS
	// reports 0 rows for a same-value update while the row still exists).
	SaveGroup(ctx context.Context, id uint16, g Group) (*Group, error)
	// DeleteGroup atomically removes the group: the adapter performs the
	// existence check, the user_group_map reference check and the delete in one
	// transaction, so two concurrent deletes yield exactly one success and one
	// not_found. It returns:
	//
	//	nil               — deleted;
	//	ErrNotFound       — no such row (not_found takes priority over in_use);
	//	ErrUserGroupInUse — still referenced by user_group_map.
	//
	// The protected-id check (id ∈ {1,2}) is a pure domain rule the service
	// applies before calling DeleteGroup; ids 1 and 2 are always seeded so the
	// precedence (protected before in_use) matches v11.
	DeleteGroup(ctx context.Context, id uint16) error
}

// GroupService implements the D08 member-group CRUD on top of a GroupStore. It
// owns validation, normalization, ordering/pagination and the deletion
// protection; the store owns persistence.
type GroupService struct {
	store GroupStore
	now   func() time.Time
}

// NewGroupService builds a group CRUD service over the given store.
func NewGroupService(store GroupStore) *GroupService {
	return &GroupService{store: store, now: time.Now}
}

// List returns every group ordered id ASC, paginated 1-indexed, with the total
// count (v11 UserGroupService::list {items,total}).
func (s *GroupService) List(ctx context.Context, page, perPage int) ([]Group, int, error) {
	rows, err := s.store.ListGroups(ctx)
	if err != nil {
		return nil, 0, err
	}
	// v11 `order('id', 'asc')`.
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return paginate(rows, page, perPage), len(rows), nil
}

// Detail returns the group with the given id, or ErrNotFound (404).
func (s *GroupService) Detail(ctx context.Context, id uint16) (*Group, error) {
	g, found, err := s.store.FindGroup(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return g, nil
}

// Create inserts a new group. Name is required (guarded, ≤30 runes); status
// defaults to 1; type_rules/popedom default to empty. Unknown/absent fields are
// the HTTP adapter's concern (this slice validates submitted fields only).
func (s *GroupService) Create(ctx context.Context, in GroupWrite) (*Group, error) {
	now := s.now().Format(DateTimeLayout)

	name, err := assertGuardedName(derefOr(in.Name, ""))
	if err != nil {
		return nil, err
	}

	status := 1
	if in.Status != nil {
		status, err = assertGroupStatus(*in.Status)
		if err != nil {
			return nil, err
		}
	}

	typeRules, err := normalizeTypeRules(sliceOrNil(in.TypeRules))
	if err != nil {
		return nil, err
	}
	popedom, err := normalizePopedom(mapOrNil(in.Popedom))
	if err != nil {
		return nil, err
	}

	return s.store.CreateGroup(ctx, Group{
		Name:      name,
		Status:    status,
		TypeRules: typeRules,
		Popedom:   popedom,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

// Update performs a partial update: nil fields keep the stored value. A
// submitted name/status/type_rules/popedom is validated; disabling (status=0) a
// protected id (1 游客 / 2 默认会员) returns ErrUserGroupProtected (the same
// breakage as delete). An empty update only bumps updated_at, mirroring v11.
func (s *GroupService) Update(ctx context.Context, id uint16, in GroupWrite) (*Group, error) {
	existing, found, err := s.store.FindGroup(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}

	merged := *existing

	if in.Name != nil {
		name, err := assertGuardedName(*in.Name)
		if err != nil {
			return nil, err
		}
		merged.Name = name
	}
	if in.Status != nil {
		status, err := assertGroupStatus(*in.Status)
		if err != nil {
			return nil, err
		}
		if status == 0 && isProtectedID(id) {
			return nil, ErrUserGroupProtected
		}
		merged.Status = status
	}
	if in.TypeRules != nil {
		rules, err := normalizeTypeRules(*in.TypeRules)
		if err != nil {
			return nil, err
		}
		merged.TypeRules = rules
	}
	if in.Popedom != nil {
		p, err := normalizePopedom(*in.Popedom)
		if err != nil {
			return nil, err
		}
		merged.Popedom = p
	}

	merged.UpdatedAt = s.now().Format(DateTimeLayout)
	return s.store.SaveGroup(ctx, id, merged)
}

// Delete removes a group. A protected id (1 游客 / 2 默认会员) returns
// ErrUserGroupProtected; a group still referenced by user_group_map returns
// ErrUserGroupInUse; an absent id returns ErrNotFound (404).
func (s *GroupService) Delete(ctx context.Context, id uint16) error {
	if isProtectedID(id) {
		return ErrUserGroupProtected
	}
	return s.store.DeleteGroup(ctx, id)
}

// assertGroupStatus validates a status value: 0 停用 / 1 启用.
func assertGroupStatus(status int) (int, error) {
	if status != 0 && status != 1 {
		return 0, ErrValidation
	}
	return status, nil
}

// normalizeTypeRules validates and dedupes the type_rules entries, preserving
// first-occurrence order (v11 array_keys of a keyed map). Each entry is the
// wildcard `*` or a type id in 1..65535.
func normalizeTypeRules(rules []TypeRule) ([]TypeRule, error) {
	seenWildcard := false
	seen := make(map[int]bool, len(rules))
	out := make([]TypeRule, 0, len(rules))
	for _, r := range rules {
		if r.Wildcard {
			if !seenWildcard {
				seenWildcard = true
				out = append(out, r)
			}
			continue
		}
		if r.TypeID < 1 || r.TypeID > maxTypeID {
			return nil, ErrValidation
		}
		if !seen[r.TypeID] {
			seen[r.TypeID] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// normalizePopedom validates the popedom object: top-level keys are `*` or a
// decimal type id in 1..65535, each value maps columns 1..5 to a bool. An empty
// (nil or empty) object is allowed and normalized to an empty map (v11 stores
// `{}`).
func normalizePopedom(p map[string]map[int]bool) (map[string]map[int]bool, error) {
	if p == nil {
		return map[string]map[int]bool{}, nil
	}
	out := make(map[string]map[int]bool, len(p))
	for key, cols := range p {
		if key != "*" {
			n, err := strconv.Atoi(key)
			if err != nil || n < 1 || n > maxTypeID {
				return nil, ErrValidation
			}
		}
		cm := make(map[int]bool, len(cols))
		for ck, cv := range cols {
			if ck < 1 || ck > 5 {
				return nil, ErrValidation
			}
			cm[ck] = cv
		}
		out[key] = cm
	}
	return out, nil
}

func derefOr(s *string, def string) string {
	if s == nil {
		return def
	}
	return *s
}

func sliceOrNil(s *[]TypeRule) []TypeRule {
	if s == nil {
		return nil
	}
	return *s
}

func mapOrNil(m *map[string]map[int]bool) map[string]map[int]bool {
	if m == nil {
		return nil
	}
	return *m
}
