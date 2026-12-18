package hooks

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
)

// Resolver is the minimal rule/unlock seam the Handle depends on. It abstracts
// "which rule does this vod hit" and "has this user unlocked that scope" so the
// Handle is exercisable with synthetic doubles and no database. Production
// wires ServiceResolver over the parent package's mpt.Service (the same shared
// rules the play/download gate consumes) plus a vod.type_id lookup.
type Resolver interface {
	// ApplicableRule resolves the one enabled rule the vod must pay against, or
	// nil when the plugin is disabled or no enabled rule matches.
	ApplicableRule(ctx context.Context, vodID int64) (*mpt.Rule, error)
	// IsUnlocked reports whether the user has unlocked the given scope.
	IsUnlocked(ctx context.Context, userID int64, scopeType string, scopeID int64) (bool, error)
}

// Logger receives the order.after_pay audit line (v11 Log::info). The zero
// value of a Plugin uses a no-op logger.
type Logger interface {
	Info(msg string)
}

// VodTypeID resolves a vod's type_id by id. ok=false means the vod does not
// exist (nothing to annotate). Production reads the vod table; the detail hook
// payload carries only the vod id, not its type_id (docs/contracts/plugin.md
// §4), so the rule resolution needs this extra lookup first.
type VodTypeID func(ctx context.Context, vodID int64) (typeID int64, ok bool, err error)

// ServiceResolver adapts the parent package's mpt.Service to Resolver. The
// detail hook carries only the vod id, so ApplicableRule first resolves the
// vod's type_id, then delegates to mpt.Service.FindApplicableRule; IsUnlocked
// delegates to mpt.Service.IsUnlockedByScope. It is fail-closed: a nil Service
// or a nil VodTypeID reports "no rule" rather than panicking or fabricating
// annotation data.
type ServiceResolver struct {
	Service   *mpt.Service
	VodTypeID VodTypeID
}

// ApplicableRule implements Resolver.
func (r *ServiceResolver) ApplicableRule(ctx context.Context, vodID int64) (*mpt.Rule, error) {
	if r == nil || r.Service == nil || r.VodTypeID == nil {
		return nil, nil
	}
	typeID, ok, err := r.VodTypeID(ctx, vodID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return r.Service.FindApplicableRule(ctx, typeID, vodID)
}

// IsUnlocked implements Resolver.
func (r *ServiceResolver) IsUnlocked(ctx context.Context, userID int64, scopeType string, scopeID int64) (bool, error) {
	if r == nil || r.Service == nil {
		return false, nil
	}
	return r.Service.IsUnlockedByScope(ctx, userID, scopeType, scopeID)
}

// noopResolver is the nil-resolver fallback: no rule ever matches, so the
// Handle contributes nothing. This keeps the plugin constructible without a
// wired resolver (the same fail-safe convention as socialws/aicontent).
type noopResolver struct{}

func (noopResolver) ApplicableRule(context.Context, int64) (*mpt.Rule, error) {
	return nil, nil
}

func (noopResolver) IsUnlocked(context.Context, int64, string, int64) (bool, error) {
	return false, nil
}
