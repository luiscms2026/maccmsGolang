package invite

import (
	"context"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// FixedWindowCounter is the injected "Valkey 限频接口" for the visit daily
// cap: it mirrors v11 SocialRateLimiter::incrementFixedWindow — the atomic
// INCR + EXPIRE fixed-window counter VisitRecordService uses for the
// per-(user, ip, date) daily cap. The integrator wires the real
// SocialRateLimiter; tests use an in-memory double. A Valkey failure surfaces
// as an error and propagates (v11 incrementFixedWindow throws RedisException;
// it is not fail-closed here).
type FixedWindowCounter interface {
	// IncrementFixedWindow atomically increments the counter for
	// (domain, identity) and returns the count after this call. windowSeconds
	// is the TTL set on the first increment; the identity embeds the date so
	// the window resets daily.
	IncrementFixedWindow(ctx context.Context, domain, identity string, windowSeconds int) (int, error)
}

// InviterResolver resolves the inviter identity for a visit (v11
// InviteVisitService's two lookup paths). The integrator bridges
// member/invite's Service here; tests use an in-memory double.
type InviterResolver interface {
	// FindActiveByCode returns the inviter's user id for a normalized invite
	// code, or found=false. It must gate on status=1 and a byte-exact code
	// match (v11 codeMatches), so a pending/banned/unknown inviter and an
	// empty code all resolve to found=false (indistinguishable, issue #815).
	FindActiveByCode(ctx context.Context, normalizedCode string) (userID int64, found bool, err error)
	// FindByID returns whether the member with userID exists. v11
	// trackVisitByUserId has no status gate (issue #820).
	FindByID(ctx context.Context, userID int64) (bool, error)
}

// InviteVisitService implements the D18 daily visit reward (v11
// InviteVisitService::trackVisit / trackVisitByUserId). A visit is a public,
// registration-independent trigger: it resolves the inviter, atomically counts
// the per-(user, ip, day) occurrence through the injected fixed-window counter
// and, when still within the daily cap and invite_visit_points > 0, credits the
// inviter via the ledger with idempotency key
// `visit:<date>:<ip>:<count>` (the count keeps same-day visits from
// colliding).
type InviteVisitService struct {
	ledger   Ledger
	resolver InviterResolver
	limiter  FixedWindowCounter
	config   ConfigProvider
	now      func() time.Time
}

// NewVisitService returns an InviteVisitService. A nil config yields the zero
// Config (no visit points). The clock defaults to time.Now (v11 date('Y-m-d')
// in the server's local time).
func NewVisitService(ledger Ledger, resolver InviterResolver, limiter FixedWindowCounter, config ConfigProvider) *InviteVisitService {
	if config == nil {
		config = defaultConfig
	}
	return &InviteVisitService{ledger: ledger, resolver: resolver, limiter: limiter, config: config, now: time.Now}
}

// TrackVisit mirrors v11 trackVisit: normalize the submitted invite code; an
// empty code, an unknown code or a non-active inviter all resolve to nothing
// and produce no ledger row. The referer is carried for the out-of-scope
// visit-row write (v11 VisitRecordService stores it); this points slice only
// needs it for the caller's visit record, not for the ledger.
func (s *InviteVisitService) TrackVisit(ctx context.Context, inviteCode, visitorIP, referer string) error {
	_ = referer // visit-row write (referer column) is out of this slice's scope.

	normalized := normalizeInviteCode(inviteCode)
	if normalized == "" {
		return nil
	}

	inviterID, found, err := s.resolver.FindActiveByCode(ctx, normalized)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	return s.award(ctx, inviterID, visitorIP)
}

// TrackVisitByUserID mirrors v11 trackVisitByUserId (the v10 `user/visit?uid=`
// legacy entry): it resolves the inviter by member id with no status gate. A
// non-positive id or a missing member produces no ledger row.
func (s *InviteVisitService) TrackVisitByUserID(ctx context.Context, userID int64, visitorIP, referer string) error {
	_ = referer

	if userID <= 0 {
		return nil
	}

	found, err := s.resolver.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	return s.award(ctx, userID, visitorIP)
}

// award runs the shared daily-cap + reward logic (v11 InviteVisitService::
// award). It counts the visit first (so a points==0 config still counts the
// visit), then, only when within the cap and invite_visit_points > 0, records
// the ledger row. The idempotency key embeds the same-day count, so each
// within-limit visit is a distinct row and an over-limit visit writes nothing.
func (s *InviteVisitService) award(ctx context.Context, inviterID int64, visitorIP string) error {
	cfg := s.config()

	date := s.now().Format(dateLayout)
	identity := strconv.FormatInt(inviterID, 10) + ":" + visitorIP + ":" + date

	count, err := s.limiter.IncrementFixedWindow(ctx, visitScope, identity, visitWindowSeconds)
	if err != nil {
		return err
	}
	if count > max(1, cfg.InviteVisitDailyLimit) {
		return nil
	}

	points := cfg.InviteVisitPoints
	if points <= 0 {
		return nil
	}

	_, err = s.ledger.Record(ctx, inviterID, ledger.BizInviteVisit,
		"visit:"+date+":"+visitorIP+":"+strconv.Itoa(count), points,
		visitorIP, "邀请访问奖励")
	return err
}
