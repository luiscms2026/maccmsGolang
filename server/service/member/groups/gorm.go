package groups

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
	"gorm.io/gorm"
)

// vipTimeLayout is v11's second-precision MySQL `datetime` format for
// user.vip_end_at. The adapter normalizes the stored value to UTC (see
// parseVIPEndAt) — the same location callers must pass `now` in (vip.IsActive
// truncates `now` to its own whole second).
const vipTimeLayout = "2006-01-02 15:04:05"

// GormStore is the production Store adapter over the v11 `user`,
// `user_group_map` and `user_group` tables. It implements:
//
//   - Store (MappedGroupIDs / VipEndAt / PaidMappedUserIDs /
//     DeletePaidMappings) so groups.Service computes effective group ids and
//     runs the idempotent expire-vip cleanup over real rows;
//   - UserExistence (UserExists) so ExpireVIP can skip an orphan
//     `user_group_map` row whose owning `user` row is gone (v11 selects the
//     expired ids through a join against the `user` table);
//   - the `user_group` definition read (GroupDefinitions) for the
//     status/type_rules/popedom columns the content gate consumes.
//
// It reads only the columns this package's rules need — `user.vip_end_at` and
// `user_group.id/status/type_rules/popedom` — via raw column projection; the
// full `user`/`user_group` row shapes are owned by the registration / points /
// group-admin owners, not this package.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var (
	_ Store         = (*GormStore)(nil)
	_ UserExistence = (*GormStore)(nil)
)

// MappedGroupIDs implements Store. It returns the user's `user_group_map`
// group ids in a deterministic storage order (sort ASC, then group_id ASC —
// v11's `column('group_id')` has no explicit ORDER BY, so the adapter pins one
// for reproducibility; the composite primary key (user_id, group_id) yields the
// same relative order for a single user).
func (g *GormStore) MappedGroupIDs(ctx context.Context, userID uint32) ([]uint16, error) {
	var raw []int64
	if err := g.db.WithContext(ctx).
		Raw(`SELECT group_id FROM user_group_map WHERE user_id = ? ORDER BY sort ASC, group_id ASC`, userID).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	ids := make([]uint16, len(raw))
	for i, v := range raw {
		ids[i] = uint16(v)
	}
	return ids, nil
}

// VipEndAt implements Store. It returns the user's `user.vip_end_at`, nil for
// NULL or an absent user row. The stored `Y-m-d H:i:s` text is parsed into UTC
// — the location `now` is normalized to — which is the adapter's timezone
// normalization contract (see vip.IsActive).
func (g *GormStore) VipEndAt(ctx context.Context, userID uint32) (*time.Time, error) {
	var raw sql.NullString
	if err := g.db.WithContext(ctx).
		Raw(`SELECT vip_end_at FROM user WHERE id = ?`, userID).
		Row().Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if !raw.Valid {
		return nil, nil
	}
	return parseVIPEndAt(raw.String)
}

// PaidMappedUserIDs implements Store. It returns the distinct user ids that
// hold at least one paid group mapping (group_id > vip.DefaultGroupID), sorted
// ascending (the SQL predicate is order-insensitive).
func (g *GormStore) PaidMappedUserIDs(ctx context.Context) ([]uint32, error) {
	var raw []int64
	if err := g.db.WithContext(ctx).
		Raw(`SELECT DISTINCT user_id FROM user_group_map WHERE group_id > ? ORDER BY user_id ASC`, vip.DefaultGroupID).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	ids := make([]uint32, len(raw))
	for i, v := range raw {
		ids[i] = uint32(v)
	}
	return ids, nil
}

// DeletePaidMappings implements Store. It deletes the paid rows (group_id >
// vip.DefaultGroupID) for the given user ids and returns the affected row
// count (v11 UserExpireVipService::run step 3).
func (g *GormStore) DeletePaidMappings(ctx context.Context, userIDs []uint32) (int64, error) {
	if len(userIDs) == 0 {
		return 0, nil
	}
	res := g.db.WithContext(ctx).
		Exec(`DELETE FROM user_group_map WHERE group_id > ? AND user_id IN ?`, vip.DefaultGroupID, userIDs)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// UserExists implements UserExistence: it reports whether the user row exists
// (v11 `user` table), so ExpireVIP can skip an orphan `user_group_map` row
// whose owning user has been physically deleted.
func (g *GormStore) UserExists(ctx context.Context, userID uint32) (bool, error) {
	var n int64
	if err := g.db.WithContext(ctx).
		Raw(`SELECT COUNT(*) FROM user WHERE id = ?`, userID).
		Row().Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// RuleKey is one `user_group.type_rules` entry / `user_group.popedom` top-level
// key: a concrete type id, or the wildcard `*`. It is the storage-side twin of
// the access package's group-definition key (access.Key); this package cannot
// import access (access's own test imports groups, which would form an import
// cycle), so the definition read below carries this self-contained shape and
// the integrator adapts between the two at wiring time.
type RuleKey struct {
	// TypeID is the concrete type id; 0 when Wildcard is true.
	TypeID int
	// Wildcard reports whether this key is the `*` wildcard.
	Wildcard bool
}

// WildcardRuleKey is the `*` key shared by type_rules and popedom.
var WildcardRuleKey = RuleKey{Wildcard: true}

// GroupDefinition is one `user_group` definition row consumed by the content
// gate: status, type_rules and popedom. The pricing / points columns are
// intentionally absent — they belong to the points/trade owners, not this
// slice.
//
// Popedom maps a RuleKey (concrete type id or wildcard) to its per-column
// grants (column 1..5 -> granted). A concrete type_id key is authoritative
// over the wildcard even when it carries no true columns (see the access
// package's Allows for the precedence rule).
type GroupDefinition struct {
	ID      uint16
	Status  int
	Rules   []RuleKey
	Popedom map[RuleKey]map[int]bool
}

// groupRow is the read-only scan shape for GroupDefinitions. The JSON columns
// are read as nullable text and parsed at the boundary (see parseTypeRules /
// parsePopedom); NULL and absent rows both fold to "no definition".
type groupRow struct {
	ID        int64   `gorm:"column:id"`
	Status    int     `gorm:"column:status"`
	TypeRules *string `gorm:"column:type_rules"`
	Popedom   *string `gorm:"column:popedom"`
}

// GroupDefinitions returns the `user_group` definition rows for the given ids;
// ids with no definition are simply absent from the result (mirroring the
// access package's Definitions.Get contract, and v11's groupDefinitions() keyed
// by id). A NULL/empty type_rules or popedom folds to no rules / no grants
// (fail-closed, matching v11 GROUP_SAFE_DEFAULTS). The v11 cached "all
// definitions" read and the Valkey `user_group` domain cache are the
// integrator's concern, not this adapter.
func (g *GormStore) GroupDefinitions(ctx context.Context, ids []uint16) (map[uint16]GroupDefinition, error) {
	if len(ids) == 0 {
		return map[uint16]GroupDefinition{}, nil
	}
	var rows []groupRow
	if err := g.db.WithContext(ctx).
		Table("user_group").
		Select("id", "status", "type_rules", "popedom").
		Where("id IN ?", ids).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint16]GroupDefinition, len(rows))
	for _, r := range rows {
		out[uint16(r.ID)] = GroupDefinition{
			ID:      uint16(r.ID),
			Status:  r.Status,
			Rules:   parseTypeRules(r.TypeRules),
			Popedom: parsePopedom(r.Popedom),
		}
	}
	return out, nil
}

// parseTypeRules parses the `user_group.type_rules` JSON column (an array of
// concrete type ids and/or the wildcard `*`, e.g. `["*"]` or `[1,2,"*"]`) into
// RuleKeys. NULL/empty/`[]` yields no rules (fail-closed: the group allows
// nothing).
func parseTypeRules(raw *string) []RuleKey {
	if raw == nil || *raw == "" {
		return nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal([]byte(*raw), &arr); err != nil {
		return nil
	}
	if len(arr) == 0 {
		return nil
	}
	rules := make([]RuleKey, 0, len(arr))
	for _, el := range arr {
		var s string
		if err := json.Unmarshal(el, &s); err == nil {
			if s == "*" {
				rules = append(rules, WildcardRuleKey)
			}
			continue
		}
		var n int
		if err := json.Unmarshal(el, &n); err == nil {
			rules = append(rules, RuleKey{TypeID: n})
		}
	}
	if len(rules) == 0 {
		return nil
	}
	return rules
}

// parsePopedom parses the `user_group.popedom` JSON column (an object mapping
// a `*` or numeric type-id key to an object of column 1..5 -> bool, e.g.
// `{"*":{"1":true,...}}` or `{"1":{"3":true}}`) into GroupDefinition.Popedom.
// NULL/empty yields nil; a top-level key that is neither `*` nor numeric is
// dropped (fail-closed).
func parsePopedom(raw *string) map[RuleKey]map[int]bool {
	if raw == nil || *raw == "" {
		return nil
	}
	var m map[string]map[string]bool
	if err := json.Unmarshal([]byte(*raw), &m); err != nil {
		return nil
	}
	if len(m) == 0 {
		return nil
	}
	out := make(map[RuleKey]map[int]bool, len(m))
	for k, cols := range m {
		key, ok := parseRuleKey(k)
		if !ok {
			continue
		}
		cm := make(map[int]bool, len(cols))
		for ck, cv := range cols {
			n, err := strconv.Atoi(ck)
			if err != nil {
				continue
			}
			cm[n] = cv
		}
		out[key] = cm
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseRuleKey converts a popedom top-level JSON key (`*` or a numeric type
// id) into a RuleKey. ok is false for a key that is neither.
func parseRuleKey(k string) (RuleKey, bool) {
	if k == "*" {
		return WildcardRuleKey, true
	}
	n, err := strconv.Atoi(k)
	if err != nil {
		return RuleKey{}, false
	}
	return RuleKey{TypeID: n}, true
}

// parseVIPEndAt converts a scanned `user.vip_end_at` string into a
// second-precision time.Time in UTC. The SQLite / parseTime=false read is
// already the v11 `Y-m-d H:i:s` literal; the production parseTime=true MySQL
// dialector scans a DATETIME column into a string as RFC3339(Nano) text, which
// is parsed back to the same wall-clock instant. A blank value is nil (NULL).
func parseVIPEndAt(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	if t, err := time.ParseInLocation(vipTimeLayout, s, time.UTC); err == nil {
		return &t, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("groups: cannot parse vip_end_at %q", s)
}
