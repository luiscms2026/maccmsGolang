// Package access implements the D08 「内容门禁」 slice: the single-point
// content-gate decision that v11 owns in UserAccessService::isAllowed /
// ::groupAllows (app/common/service/UserAccessService.php) and that Vod/Art/
// Manga public services call for their isPlayBlocked/isDownBlocked/isBlocked
// verdicts. It is the piece the member/vip slice deliberately left out —
// vip.EffectiveGroupIDs computes *which* group ids are effective at read time,
// but not whether those groups allow a given (type_id, action).
//
// This package is pure and self-contained: the effective group ids are injected
// (typically by member/groups.Service, which already wires user_group_map +
// user.vip_end_at), and the user_group definitions (type_rules / popedom /
// status) are injected through the Definitions source. No database, cache or
// network is involved. Persistence, the Valkey `user_group` definition cache
// and the HTTP adapters are out of scope (待联调), as is the member-system
// on/off switch (`user.status`) that v11's isAllowed() checks before
// groupAllows() — that thin wrapper belongs to the config owner and is
// documented on Service.IsAllowed.
//
// v11 semantic anchors (UserAccessService::groupAllows, with the same
// multi-group union semantics as v10 check_user_popedom's foreach+break):
//
//   - the five actions list/detail/play/down/trysee map to popedom columns
//     1/2/3/4/5 (ACTION_COLUMNS; the five checkboxes in the admin group form);
//   - a group allows a (type_id, action) only when its type_rules contains the
//     type_id or the wildcard `*` AND its popedom grants the action's column
//     for that type_id — a concrete type_id key in popedom takes precedence
//     over the `*` key even when it is empty (PHP `??` null-coalescing, not
//     `?:` truthiness), so an empty per-type grant never silently inherits the
//     wildcard grant;
//   - effective groups are first filtered to status === 1 (a disabled group can
//     never allow, matching v11 effectiveGroups());
//   - any one effective group allowing is enough.
package access

import "errors"

// The five content-access actions (v11 UserAccessService::ACTION_COLUMNS keys).
// They are an internal constant set, not user input.
const (
	ActionList   = "list"
	ActionDetail = "detail"
	ActionPlay   = "play"
	ActionDown   = "down"
	ActionTrysee = "trysee"
)

// ErrUnknownAction is returned for an action outside the five above. v11
// throws InvalidArgumentException; the Go slice surfaces it as an error so the
// HTTP adapter can map it to a programming-error response.
var ErrUnknownAction = errors.New("member/access: unknown content access action")

// actionColumn maps an action name to its 1-based popedom column (v11
// UserAccessService::ACTION_COLUMNS). ok is false for unknown actions.
func actionColumn(action string) (col int, ok bool) {
	switch action {
	case ActionList:
		return 1, true
	case ActionDetail:
		return 2, true
	case ActionPlay:
		return 3, true
	case ActionDown:
		return 4, true
	case ActionTrysee:
		return 5, true
	}
	return 0, false
}

// Key identifies one type_rules entry / popedom key: a concrete type id, or
// the wildcard `*` (v11 UserAccessService::WILDCARD). Concrete type ids and
// the wildcard may be mixed in type_rules (v11 does not forbid it).
type Key struct {
	TypeID   int
	Wildcard bool
}

// WildcardKey is the `*` key shared by type_rules and popedom.
var WildcardKey = Key{Wildcard: true}

// TypeKey returns the Key for a concrete type id.
func TypeKey(typeID int) Key { return Key{TypeID: typeID} }

// Group is one user_group definition slice consumed by the access decision:
// status, type_rules and popedom (the subset of v11 GROUP_SAFE_DEFAULTS this
// gate reads). points_exempt and the pricing columns are intentionally absent
// — they belong to the points/trade owners, not this gate.
//
// Popedom maps a Key (concrete type id or wildcard) to its per-column grants
// (column 1..5 -> granted). A concrete type_id key is authoritative over the
// wildcard even when it carries no true columns; the wildcard is consulted
// only when the concrete key is absent from the map.
type Group struct {
	ID      uint16
	Status  int
	Rules   []Key
	Popedom map[Key]map[int]bool
}

// covers reports whether rules contain typeID or the wildcard `*` (v11
// `in_array($typeId, $type_rules, true) || in_array('*', $type_rules, true)`).
func covers(rules []Key, typeID int) bool {
	for _, k := range rules {
		if k.Wildcard || k.TypeID == typeID {
			return true
		}
	}
	return false
}

// Allows is the pure decision behind v11 UserAccessService::groupAllows: it
// reports whether any group in effectiveIDs allows action on typeID according
// to defs. Groups absent from defs, or whose Status != 1, are skipped
// (fail-closed, matching v11 `isset($definitions[$id]) && status === 1`).
//
// For each surviving group, the type must be covered by Rules (concrete id or
// `*`) and the action's column must be granted in Popedom — from the concrete
// type_id key if present, otherwise the wildcard key. Any one allowing group
// returns true.
func Allows(effectiveIDs []uint16, defs map[uint16]Group, typeID int, action string) (bool, error) {
	col, ok := actionColumn(action)
	if !ok {
		return false, ErrUnknownAction
	}
	for _, id := range effectiveIDs {
		g, ok := defs[id]
		if !ok || g.Status != 1 {
			continue
		}
		if !covers(g.Rules, typeID) {
			continue
		}

		cols, present := g.Popedom[TypeKey(typeID)]
		if !present {
			cols = g.Popedom[WildcardKey]
		}
		if cols[col] {
			return true, nil
		}
	}
	return false, nil
}
