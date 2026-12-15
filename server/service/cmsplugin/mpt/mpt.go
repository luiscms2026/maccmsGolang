// Package mpt implements the D07 built-in plugin `mpt`（会员付费点播）rule
// dimension slice: how a vod resolves the one pricing rule it must pay against
// when several match (the 定价冲突优先级), and how the unlock is anchored to a
// scope rather than a rule id. It mirrors v11
// app/common/service/plugin/mpt/MptRuleService.php (stage 18D).
//
// The package owns exactly the two business rules named in the task and nothing
// else:
//
//  1. Rule resolution priority (findApplicableRule): a vod may match the rule
//     of its type (scope_type=type) and the rules of every topic it belongs to
//     (scope_type=topic, via content_relation). The winning rule is the one
//     with the lowest points; a points tie is broken by the smallest rule id
//     (deterministic). Play and download are one dimension — one unlock covers
//     both (v11 P0 rework: no per-dimension pricing).
//  2. Scope-anchored unlock (unlock / isUnlockedByScope): the unlock record is
//     keyed by (user_id, scope_type, scope_id), not by rule_id. Deleting rule A
//     and recreating rule B for the same scope therefore never asks an already
//     paid user to pay twice (v11 P1-1 rework). The points debit is idempotent
//     by the key "mpt_scope:<scope_type>:<scope_id>", with the unique index
//     (user_id, scope_type, scope_id) as the second, concurrency-safe defense.
//
// It is a self-contained slice: persistence (plugin status, plugin_mpt_rule,
// plugin_mpt_unlock, content_relation) and the points debit are expressed
// through the Repository interface, and the actual points-ledger implementation
// is a different task (points/ledger, wave T17). Tests run against an in-memory
// repository with synthetic data only; no database, network or real data is
// involved. The vod detail_output / order.after_pay hook wiring, the HTTP
// adapter and the admin CRUD are separate concerns (待联调).
package mpt

import (
	"errors"
	"fmt"
)

// Scope types (v11 MptRuleService::SCOPE_TYPE / SCOPE_TOPIC). They are the
// stable business identity an unlock record anchors on.
const (
	ScopeType  = "type"  // 分类，scope_id 解释为 type.id
	ScopeTopic = "topic" // 专题，scope_id 解释为 topic.id
)

// scopeTypes is the whitelist in declaration order. Do not mutate.
var scopeTypes = []string{ScopeType, ScopeTopic}

// ScopeTypes returns the two scope types in declaration order. The returned
// slice is a copy.
func ScopeTypes() []string { return append([]string(nil), scopeTypes...) }

// IsScopeType reports whether s is one of the two scope types.
func IsScopeType(s string) bool {
	for _, t := range scopeTypes {
		if s == t {
			return true
		}
	}
	return false
}

// content_relation mid constants used to resolve a vod's topics (v11
// TopicService::MID / TopicPublicService::MID_VOD). They live here because the
// topic-branch of rule resolution is mpt-specific knowledge; the GORM adapter
// uses them when querying content_relation.
const (
	RelationMidTopic = 3 // src_mid：专题
	RelationMidVod   = 1 // dst_mid：影片
)

// RuleStatus is plugin_mpt_rule.status (0=禁用 1=启用).
type RuleStatus int8

// The two rule statuses.
const (
	RuleDisabled RuleStatus = 0
	RuleEnabled  RuleStatus = 1
)

// Rule is the subset of a plugin_mpt_rule row this slice reads.
type Rule struct {
	ID        int64
	ScopeType string
	ScopeID   int64
	Points    int64
	Status    RuleStatus
}

// Unlock is the subset of a plugin_mpt_unlock row this slice writes. RuleID is
// only the audit snapshot of which rule was hit at unlock time; it does not
// participate in uniqueness (v11 P1-1 rework).
type Unlock struct {
	UserID    int64
	ScopeType string
	ScopeID   int64
	RuleID    int64
	Points    int64
}

// Machine codes carried by this package's errors, matching v11 ErrorCode so the
// HTTP adapter maps them 1:1 (mpt_rule_not_found → 404, the rest → 422).
const (
	CodeNotEnabled   = "plugin_not_enabled"
	CodeRuleNotFound = "mpt_rule_not_found"
	CodeRuleDisabled = "mpt_rule_disabled"
)

// Sentinel errors, returned directly (unwrapped) so callers can use errors.Is.
var (
	ErrNotEnabled   = errors.New("mpt: plugin_not_enabled")
	ErrRuleNotFound = errors.New("mpt: mpt_rule_not_found")
	ErrRuleDisabled = errors.New("mpt: mpt_rule_disabled")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotEnabled):
		return CodeNotEnabled
	case errors.Is(err, ErrRuleNotFound):
		return CodeRuleNotFound
	case errors.Is(err, ErrRuleDisabled):
		return CodeRuleDisabled
	default:
		return ""
	}
}

// UnlockResult is the outcome of Unlock, mirroring v11 MptRuleService::unlock's
// return shape. Already=true means the scope was already unlocked and no points
// were charged (Points is 0).
type UnlockResult struct {
	Unlocked bool
	Points   int64
	Already  bool
}

// IdempotencyKey builds the mpt scope idempotency key used by the points ledger
// (v11 "mpt_scope:<scope_type>:<scope_id>"). It anchors on the scope, not the
// rule id, so a recreated rule for the same scope cannot double-charge.
func IdempotencyKey(scopeType string, scopeID int64) string {
	return fmt.Sprintf("mpt_scope:%s:%d", scopeType, scopeID)
}

// SelectRule resolves the winning rule among candidates per v11
// findApplicableRule's priority: the lowest points, ties broken by the smallest
// id (deterministic). Candidates are assumed to be already enabled (status=1) —
// the repository filters status exactly like the v11 SQL where('status', 1).
// It reports ok=false when candidates is empty.
func SelectRule(candidates []Rule) (Rule, bool) {
	if len(candidates) == 0 {
		return Rule{}, false
	}
	best := candidates[0]
	for _, r := range candidates[1:] {
		if r.Points < best.Points || (r.Points == best.Points && r.ID < best.ID) {
			best = r
		}
	}
	return best, true
}
