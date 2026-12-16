package malladmin

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
)

// Goods dictionary validation constants, mirroring MallGoodsService.
const (
	// maxVipDays is the `ext.days` upper bound (about 100 years), only guarding
	// against vip_end_at overflow (MallGoodsService::MAX_VIP_DAYS).
	maxVipDays = 36500
	// minPaidGroupID is the lowest id that may be a redeemable vip target
	// (id<=2 are guest/default groups, MallGoodsService::MIN_PAID_GROUP_ID).
	minPaidGroupID = 3
)

var (
	goodsTypes      = []string{TypeVip, TypeCard, TypeDownloadQuota, TypeEntity}
	vipDurations    = []string{"day", "week", "month", "year"}
	cardModes       = []string{"generate", "assign"}
	cardRoleCharset = []string{"letter", "num"}
)

// userExtKeys is the front-end ext whitelist (MallGoodsService::USER_EXT_KEYS,
// issue #817): delivery-rule fields must not leak to the public goods list.
var userExtKeys = map[string][]string{
	TypeVip:           {"days", "duration"},
	TypeDownloadQuota: {"quota"},
	TypeCard:          {"card_money", "card_points"},
}

// snapshotExtHidden is the member-side order snapshot.ext blacklist
// (MallOrderService::SNAPSHOT_EXT_HIDDEN): card issue rules are stripped from
// the snapshot a member sees.
var snapshotExtHidden = map[string]struct{}{
	"card_mode": {},
	"role_no":   {},
	"role_pwd":  {},
}

// ParseGoodsBody validates the raw JSON-decoded goods write body against the
// seven-key whitelist (name/type/points/stock/sort/status/ext), mirroring the
// v11 controller's `array_diff_key` check plus MallGoodsWriteValidate. Any
// extra key, a missing name/type/points/stock, a non-string name/type, a
// non-integer points/stock/sort/status or a non-map ext yields
// ErrValidationFailed (422). sort/status/ext are optional and default to 0 / 1
// (on-shelf) / {} respectively. The per-type ext semantic validation happens
// in GoodsService (it needs the user_group lookup for vip).
func ParseGoodsBody(body map[string]any) (GoodsInput, error) {
	for k := range body {
		switch k {
		case "name", "type", "points", "stock", "sort", "status", "ext":
		default:
			return GoodsInput{}, ErrValidationFailed
		}
	}

	in := GoodsInput{Sort: 0, Status: StatusOnShelf, Ext: map[string]any{}}

	raw, ok := body["name"]
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	name, ok := raw.(string)
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	in.Name = name

	raw, ok = body["type"]
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	typ, ok := raw.(string)
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	in.Type = typ

	raw, ok = body["points"]
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	points, ok := asInt(raw)
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	in.Points = points

	raw, ok = body["stock"]
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	stock, ok := asInt(raw)
	if !ok {
		return GoodsInput{}, ErrValidationFailed
	}
	in.Stock = stock

	if raw, ok := body["sort"]; ok {
		sortVal, ok := asInt(raw)
		if !ok {
			return GoodsInput{}, ErrValidationFailed
		}
		in.Sort = sortVal
	}
	if raw, ok := body["status"]; ok {
		status, ok := asInt(raw)
		if !ok || status < 0 || status > 1 {
			return GoodsInput{}, ErrValidationFailed
		}
		in.Status = int8(status)
	}
	if raw, ok := body["ext"]; ok {
		ext, ok := raw.(map[string]any)
		if !ok {
			return GoodsInput{}, ErrValidationFailed
		}
		in.Ext = ext
	}

	return in, nil
}

// ParseCompleteBody validates the raw JSON-decoded complete body against the
// single-key whitelist (delivery), mirroring AdminMallOrderCompleteValidate:
// an unknown key or a non-map delivery yields ErrValidationFailed (422); an
// absent delivery is treated as the empty map (v11 defaults to []).
func ParseCompleteBody(body map[string]any) (map[string]any, error) {
	for k := range body {
		if k != "delivery" {
			return nil, ErrValidationFailed
		}
	}
	raw, ok := body["delivery"]
	if !ok {
		return map[string]any{}, nil
	}
	delivery, ok := raw.(map[string]any)
	if !ok {
		return nil, ErrValidationFailed
	}
	return delivery, nil
}

// normalizeExt validates and normalizes the ext map for a goods type, mirroring
// MallGoodsService::normalize + assertValid{Vip,Card,DownloadQuota}Ext. It
// returns a fresh map with the canonical shape the redeem delivery flow
// consumes. entity passes through unchanged (v11 does not validate entity
// ext). vip checks group existence via Store.GroupEnabled.
func (s *GoodsService) normalizeExt(ctx context.Context, typ string, ext map[string]any) (map[string]any, error) {
	switch typ {
	case TypeVip:
		return normalizeVipExt(ctx, ext, s.store)
	case TypeCard:
		return normalizeCardExt(ext)
	case TypeDownloadQuota:
		return normalizeDownloadQuotaExt(ext)
	default: // TypeEntity
		if ext == nil {
			return map[string]any{}, nil
		}
		return ext, nil
	}
}

// groupLookup is the narrow slice of Store the vip ext validation needs (the
// 08-domain user_group existence check). Store satisfies it.
type groupLookup interface {
	GroupEnabled(ctx context.Context, groupID int64) (bool, error)
}

func normalizeVipExt(ctx context.Context, ext map[string]any, groups groupLookup) (map[string]any, error) {
	groupID, ok := asInt(ext["group_id"])
	if !ok || groupID < minPaidGroupID {
		return nil, ErrValidationFailed
	}

	var normalized map[string]any
	if v, present := ext["days"]; present {
		days, ok := asInt(v)
		if !ok || days < 1 || days > maxVipDays {
			return nil, ErrValidationFailed
		}
		normalized = map[string]any{"group_id": groupID, "days": days}
	} else {
		duration, ok := ext["duration"].(string)
		if !ok || !inStrings(duration, vipDurations) {
			return nil, ErrValidationFailed
		}
		normalized = map[string]any{"group_id": groupID, "duration": duration}
	}

	if groups != nil {
		enabled, err := groups.GroupEnabled(ctx, groupID)
		if err != nil {
			return nil, err
		}
		if !enabled {
			return nil, ErrValidationFailed
		}
	}
	return normalized, nil
}

func normalizeCardExt(ext map[string]any) (map[string]any, error) {
	mode := "generate"
	if v, present := ext["card_mode"]; present {
		m, ok := v.(string)
		if !ok || !inStrings(m, cardModes) {
			return nil, ErrValidationFailed
		}
		mode = m
	}

	money := 0.0
	if v, present := ext["card_money"]; present {
		m, ok := asNonNegNumber(v)
		if !ok {
			return nil, ErrValidationFailed
		}
		money = m
	}
	points := int64(0)
	if v, present := ext["card_points"]; present {
		p, ok := asInt(v)
		if !ok || p < 0 {
			return nil, ErrValidationFailed
		}
		points = p
	}
	if mode == "generate" && points < 1 {
		// generate mints a fresh card, whose redeemable points must be positive
		// (CardService::batchCreate semantics); assign's card_points=0 is the
		// legal "any tier" wildcard.
		return nil, ErrValidationFailed
	}

	roleNo := ""
	if v, present := ext["role_no"]; present {
		if s, ok := v.(string); ok && inStrings(s, cardRoleCharset) {
			roleNo = s
		}
	}
	rolePwd := ""
	if v, present := ext["role_pwd"]; present {
		if s, ok := v.(string); ok && inStrings(s, cardRoleCharset) {
			rolePwd = s
		}
	}

	return map[string]any{
		"card_mode":   mode,
		"card_money":  formatCardMoney(money),
		"card_points": points,
		"role_no":     roleNo,
		"role_pwd":    rolePwd,
	}, nil
}

func normalizeDownloadQuotaExt(ext map[string]any) (map[string]any, error) {
	quota, ok := asInt(ext["quota"])
	if !ok || quota < 1 {
		return nil, ErrValidationFailed
	}
	return map[string]any{"quota": quota}, nil
}

// filterExtForUser applies the front-end ext whitelist (userExtKeys), mirroring
// MallGoodsService::formatForUser: delivery-rule fields are dropped for the
// public goods list. entity has no whitelist and returns ext unchanged.
func filterExtForUser(typ string, ext map[string]any) map[string]any {
	keys, ok := userExtKeys[typ]
	if !ok {
		return ext
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, present := ext[k]; present {
			out[k] = v
		}
	}
	return out
}

// filterSnapshotForUser strips the snapshot.ext delivery-rule keys a member
// must not see (card_mode/role_no/role_pwd), mirroring
// MallOrderService::formatForUser. It never mutates the caller's snapshot.
func filterSnapshotForUser(snapshot map[string]any) map[string]any {
	if snapshot == nil {
		return snapshot
	}
	out := cloneMap(snapshot)
	if ext, ok := out["ext"].(map[string]any); ok {
		filtered := make(map[string]any, len(ext))
		for k, v := range ext {
			if _, hidden := snapshotExtHidden[k]; !hidden {
				filtered[k] = v
			}
		}
		out["ext"] = filtered
	}
	return out
}

// asInt coerces a JSON number / Go integer to int64. It accepts integral
// float64 (the default json.Unmarshal number type), json.Number, and Go
// integer types; it rejects strings and fractional floats (mirroring the v11
// integer shape rule).
func asInt(v any) (int64, bool) {
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int8:
		return int64(t), true
	case int16:
		return int64(t), true
	case int32:
		return int64(t), true
	case int64:
		return t, true
	case uint:
		if uint64(t) > math.MaxInt64 {
			return 0, false
		}
		return int64(t), true
	case uint64:
		if t > math.MaxInt64 {
			return 0, false
		}
		return int64(t), true
	case float64:
		if t != math.Trunc(t) || t < math.MinInt64 || t > math.MaxInt64 {
			return 0, false
		}
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// asNonNegNumber coerces card_money (an int/float in v11, never a string) to a
// non-negative float64 for formatting. It accepts Go integers, float64 and
// json.Number; strings are rejected (v11 `!is_int && !is_float` → 422).
func asNonNegNumber(v any) (float64, bool) {
	switch t := v.(type) {
	case int:
		return float64(t), t >= 0
	case int64:
		return float64(t), t >= 0
	case float64:
		return t, t >= 0
	case json.Number:
		f, err := t.Float64()
		return f, err == nil && f >= 0
	default:
		return 0, false
	}
}

// formatCardMoney renders card_money as the fixed two-decimal string v11
// stores (number_format((float)$money, 2, '.', ”)). Money is non-negative, so
// no sign handling is needed.
func formatCardMoney(v float64) string {
	return fmt.Sprintf("%.2f", v)
}

func inStrings(s string, list []string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

// cloneMap deep-copies a JSON-shaped map (scalars by value, containers cloned),
// so a caller mutating the returned map cannot pollute the stored row.
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneValue(e)
		}
		return out
	default:
		return v
	}
}
