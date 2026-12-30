package mpt

import "context"

// Repository is the persistence boundary for the mpt rule slice. A GORM adapter
// implements it in production, reading plugin.status (enabled), plugin_mpt_rule,
// plugin_mpt_unlock and content_relation (read-only), and atomically persisting
// the points debit together with the unlock row. MemoryRepo backs tests.
type ruleReader interface {
	// IsEnabled reports whether the mpt plugin is enabled (plugin.status = 2).
	// When false, rule resolution yields no rule and Unlock rejects with
	// ErrNotEnabled (v11 MptRuleService::isEnabled short-circuit).
	IsEnabled(ctx context.Context) (bool, error)

	// TypeRule returns the enabled rule for the given type id
	// (scope_type=type, status=1), or nil when none exists.
	TypeRule(ctx context.Context, typeID int64) (*Rule, error)

	// TopicRules returns the enabled rules of every topic the vod belongs to
	// (scope_type=topic, status=1), resolved through content_relation
	// (src_mid=3, dst_mid=1). It returns an empty slice when the vod has no
	// topic relations or none carry an enabled rule.
	TopicRules(ctx context.Context, vodID int64) ([]Rule, error)

	IsUnlocked(ctx context.Context, userID int64, scopeType string, scopeID int64) (bool, error)
}

type Repository interface {
	ruleReader

	// RuleByID returns the rule with the given id, regardless of its status, or
	// nil when it does not exist. Unlock() rejects a disabled rule itself
	// (v11 unlock() does a plain find() then checks status != 1).
	RuleByID(ctx context.Context, ruleID int64) (*Rule, error)

	// Unlock atomically debits points (idempotent by idempotencyKey) and inserts
	// the unlock row (user_id, scope_type, scope_id, rule_id, points). A
	// concurrent duplicate scope insert is swallowed — the idempotency key
	// ensures no double debit — mirroring v11's catch(DuplicateException).
	// It returns an error only on a genuine failure (e.g. the ledger reporting
	// insufficient balance).
	Unlock(ctx context.Context, userID, ruleID int64, scopeType string, scopeID, points int64, idempotencyKey string) error
}

type Gate struct {
	repo ruleReader
}

// Service is the mpt rule slice. It is stateless: the per-request caching the
// v11 service keeps (enabled/rule/unlocked within one request) is an
// optimization for the PHP container, not a business rule, and is left to the
// wiring layer or a future request-scoped wrapper (待联调).
type Service struct {
	Gate
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{Gate: Gate{repo: repo}, repo: repo}
}

// FindApplicableRule resolves the one enabled rule a vod must pay against, or
// nil when the plugin is disabled or no enabled rule matches. When both the
// type rule and one or more topic rules match, the winner is the lowest-points
// rule with the smallest-id tie-break (v11 findApplicableRule priority).
func (s *Gate) FindApplicableRule(ctx context.Context, typeID, vodID int64) (*Rule, error) {
	enabled, err := s.repo.IsEnabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}

	var candidates []Rule

	typeRule, err := s.repo.TypeRule(ctx, typeID)
	if err != nil {
		return nil, err
	}
	if typeRule != nil {
		candidates = append(candidates, *typeRule)
	}

	topicRules, err := s.repo.TopicRules(ctx, vodID)
	if err != nil {
		return nil, err
	}
	candidates = append(candidates, topicRules...)

	best, ok := SelectRule(candidates)
	if !ok {
		return nil, nil
	}
	return &best, nil
}

// IsVodUnlocked mirrors v11 isVodUnlocked: a vod with no applicable rule (or
// with the plugin disabled) is always passable; otherwise it is passable only
// when the current user has already unlocked the winning rule's scope. It is
// the shared gate both isPlayBlocked and isDownBlocked consume — play and
// download are one dimension.
func (s *Gate) IsVodUnlocked(ctx context.Context, userID, typeID, vodID int64) (bool, error) {
	rule, err := s.FindApplicableRule(ctx, typeID, vodID)
	if err != nil {
		return false, err
	}
	if rule == nil {
		return true, nil
	}
	return s.IsUnlockedByScope(ctx, userID, rule.ScopeType, rule.ScopeID)
}

// IsUnlockedByScope reports whether the user has unlocked the scope. Guests
// (userID <= 0) are never unlocked (v11 isUnlockedByScope short-circuit). The
// check anchors on the scope, not the rule id, so a recreated rule keeps the
// paid user unlocked.
func (s *Gate) IsUnlockedByScope(ctx context.Context, userID int64, scopeType string, scopeID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	return s.repo.IsUnlocked(ctx, userID, scopeType, scopeID)
}

// Unlock unlocks the scope of the given rule for the user, debiting points once.
// It is idempotent: re-unlocking an already-unlocked scope returns Already=true
// with no debit, and a rule deleted-then-recreated for the same scope is still
// recognized as already unlocked (scope anchoring, v11 P1-1). Two different
// scopes charge independently (idempotency keys do not cross scopes).
func (s *Service) Unlock(ctx context.Context, userID, ruleID int64) (UnlockResult, error) {
	enabled, err := s.repo.IsEnabled(ctx)
	if err != nil {
		return UnlockResult{}, err
	}
	if !enabled {
		return UnlockResult{}, ErrNotEnabled
	}

	rule, err := s.repo.RuleByID(ctx, ruleID)
	if err != nil {
		return UnlockResult{}, err
	}
	if rule == nil {
		return UnlockResult{}, ErrRuleNotFound
	}
	if rule.Status != RuleEnabled {
		return UnlockResult{}, ErrRuleDisabled
	}

	scopeType, scopeID := rule.ScopeType, rule.ScopeID

	already, err := s.repo.IsUnlocked(ctx, userID, scopeType, scopeID)
	if err != nil {
		return UnlockResult{}, err
	}
	if already {
		return UnlockResult{Unlocked: true, Points: 0, Already: true}, nil
	}

	if err := s.repo.Unlock(ctx, userID, ruleID, scopeType, scopeID, rule.Points, IdempotencyKey(scopeType, scopeID)); err != nil {
		return UnlockResult{}, err
	}

	return UnlockResult{Unlocked: true, Points: rule.Points, Already: false}, nil
}
