// This file implements the D11 pm send-side gates and the block/settings
// slice, mirroring v11 PmService (app/common/service/social/PmService.php):
//
//   - Send: POST /api/pm/messages. Order of the failure branches is exactly
//     v11 send(): pm_disabled → validation_failed (self) → content truncation
//     to ContentMaxLen runes → pm_mutual_required (allow_stranger=false and
//     not mutual) → not_found (missing recipient) → pm_blocked (recipient
//     blocked sender) → pm_stranger_blocked (allow_stranger=true, recipient
//     closed stranger PMs, and no follow relation) → too_many_requests
//     (rate limit) → word_filter_rejected (word filter reject / black keyword).
//     On success the row is persisted, then the `pm.received` SSE event is
//     published to user:<to_uid> and the `pm.new` station notification is sent
//     — both best-effort (issue #757: a broadcast/notify failure must not fail
//     the already-persisted send).
//   - Block/Unblock: POST/DELETE /api/pm/blocks/{id}. user_block is keyed by
//     the composite primary key (blocker_id, blocked_id), so re-blocking is
//     idempotent (v11 `duplicate(['created_at'])->insert`) and unblock is a
//     plain delete (idempotent).
//   - UpdateSettings: PUT /api/pm/settings, flipping user.pm_allow_stranger.
//
// The package stays self-contained and side-effect free: persistence, the
// follow-relationship reads, the word filter, the rate limiter, the SSE
// broadcaster and the notifier are all injected contracts (see SendStore,
// FollowReader, WordFilter, RateLimiter, Broadcaster, Notifier). store.go
// wires the real user/user_pm/user_block tables via the GORM SendStore; the
// follow reads, word filter, rate limiter, SSE broadcaster and notifier remain
// integrator-wired. Unit tests run against synthetic in-memory fakes; no
// database, cache, network or real data is touched by the pure slice.
package pm

import (
	"context"
	"time"
	"unicode/utf8"
)

// ContentMaxLen mirrors PmService::CONTENT_MAX_LEN and the `user_pm.content`
// column width: send truncates the content to this many runes (v10
// UserPm::saveData). The column itself is VARCHAR(500) (migration
// 20260910000008_create_user_tables.php).
const ContentMaxLen = 500

// notifyPreviewLen is the v11 notification-content truncation length:
// notifyRecipient keeps only the first 100 runes of the filtered content.
const notifyPreviewLen = 100

// pmNewTitle is the zh-Hans `notify.pm_new_title` translation ("会话"),
// mirroring lang('notify.pm_new_title'). The HTTP adapter may localize it;
// the pure slice uses the zh-Hans default, same convention as gbook.
// DefaultGuestName.
const pmNewTitle = "会话"

// pmSendDomain is the SocialRateLimiter domain for the send path (v11
// "pm_send"); the identity is "u:<from_uid>" because private messages always
// require login.
const pmSendDomain = "pm_send"

// EventTypePMReceived is the SSE event type published on a successful send,
// mirroring SseRegistry::EVENT_TYPE_PM_RECEIVED.
const EventTypePMReceived = "pm.received"

// pmNewType is the v11 NotifyTypeRegistry::TYPE_PM_NEW type string.
const pmNewType = "pm.new"

// Machine codes carried by this slice's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	CodePmDisabled         = "pm_disabled"
	CodeValidationFailed   = "validation_failed"
	CodePmMutualRequired   = "pm_mutual_required"
	CodeNotFound           = "not_found"
	CodePmBlocked          = "pm_blocked"
	CodePmStrangerBlocked  = "pm_stranger_blocked"
	CodeWordFilterRejected = "word_filter_rejected"
	CodeTooManyRequests    = "too_many_requests"
)

// Sentinel errors for the send/block slice. They are *Error values so the
// existing package Code() (errors.As on *Error) maps them back to their v11
// machine codes; tests assert Code(err).
var (
	ErrPmDisabled         = &Error{Code: CodePmDisabled}
	ErrValidationFailed   = &Error{Code: CodeValidationFailed}
	ErrPmMutualRequired   = &Error{Code: CodePmMutualRequired}
	ErrNotFound           = &Error{Code: CodeNotFound}
	ErrPmBlocked          = &Error{Code: CodePmBlocked}
	ErrPmStrangerBlocked  = &Error{Code: CodePmStrangerBlocked}
	ErrWordFilterRejected = &Error{Code: CodeWordFilterRejected}
	ErrTooManyRequests    = &Error{Code: CodeTooManyRequests}
)

// SendConfig is the resolved `pm` scope for one send request, read fresh per
// call (v11 ConfigService::get('pm')). The zero value is a disabled feature
// (Enabled=false), so a nil provider never lets a send through.
type SendConfig struct {
	// Enabled is pm.enabled: false returns ErrPmDisabled before any other check.
	Enabled bool
	// AllowStranger is pm.allow_stranger: when false the sender and recipient
	// must be mutual (pm_mutual_required otherwise); when true the stranger
	// rule (recipient pm_allow_stranger + follow relation) applies.
	AllowStranger bool
	// RateMax/RateWindow are pm.rate_max / pm.rate_window passed verbatim to
	// the limiter. The limiter itself treats max<=0 || window<=0 as "no limit"
	// (v11 SocialRateLimiter semantics).
	RateMax    int
	RateWindow int
}

// SendConfigProvider returns the resolved `pm` config for one request.
type SendConfigProvider func() SendConfig

// FilterResult is the outcome of a word-filter pass, mirroring v11
// WordFilterResult.
type FilterResult struct {
	Allowed bool
	Text    string
}

// WordFilter is the injected sensitive-word filter (v11 WordFilterService).
// Filter screens the content (strategy=reject → Allowed=false; strategy=
// replace → Text carries the replaced text that is stored verbatim);
// HitsBlackKeyword mirrors WordFilterService::hitsBlackKeyword and is evaluated
// against the XSS-filtered raw (truncated) content, not the filter output.
type WordFilter interface {
	Filter(text string) FilterResult
	HitsBlackKeyword(subject string) bool
}

// XSSFilter is the injected HTML/XSS sanitizer (v11 GbookText::filterXss),
// applied to the raw content before the black-keyword check. A nil value means
// "no sanitizer": the raw text is used, so the blacklist gate can never be
// silently bypassed.
type XSSFilter func(string) string

// RateLimiter is the injected send limiter (v11 SocialRateLimiter::assert). A
// non-nil error means the sender exceeded the window and maps to
// ErrTooManyRequests. max<=0 || window<=0 must be treated as "no limit" by the
// implementation.
type RateLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// FollowReader is the injected follow-relationship reader (v11 FollowService
// isMutual / hasFollowRelation). The pm slice never mutates follow state; it
// only asks whether a relation exists.
type FollowReader interface {
	// IsMutual reports whether a→b is an active (status=1) mutual row
	// (user_follow where user_id=a, follow_uid=b, status=1, mutual=1).
	IsMutual(ctx context.Context, a, b int64) (bool, error)
	// HasFollowRelation reports whether either direction of (a,b) is active
	// (status=1), v11 hasFollowRelation's nested OR.
	HasFollowRelation(ctx context.Context, a, b int64) (bool, error)
}

// SendStore is the persistence boundary for the send/block/settings slice. It
// spans the `user`, `user_block` and `user_pm` tables; a GORM adapter
// implements it, tests use an in-memory fake.
type SendStore interface {
	// LookupUser returns whether userID exists and its pm_allow_stranger flag
	// (v11 send's `SELECT id, pm_allow_stranger FROM user WHERE id=?`). Missing
	// user maps to ErrNotFound.
	LookupUser(ctx context.Context, userID int64) (exists bool, allowStranger bool, err error)
	// IsBlocked reports whether blockerID has blocked blockedID (user_block
	// where blocker_id=blockerID AND blocked_id=blockedID).
	IsBlocked(ctx context.Context, blockerID, blockedID int64) (bool, error)
	// InsertBlock inserts a user_block row idempotently on the composite key
	// (blocker_id, blocked_id), refreshing created_at on conflict (v11
	// `duplicate(['created_at'])->insert`).
	InsertBlock(ctx context.Context, blockerID, blockedID int64) error
	// DeleteBlock removes the user_block row (blocker_id, blocked_id),
	// idempotent when the row is absent.
	DeleteBlock(ctx context.Context, blockerID, blockedID int64) error
	// InsertMessage persists a new user_pm row and returns it with its assigned
	// id. The input carries from_uid/to_uid/content/ip/status/created_at with
	// ID zero; the store fills ID.
	InsertMessage(ctx context.Context, m *Message) (*Message, error)
	// SetAllowStranger flips user.pm_allow_stranger to 1/0.
	SetAllowStranger(ctx context.Context, userID int64, allow bool) error
}

// Broadcaster is the injected SSE broadcaster (v11 SocialBroadcaster::publish).
// It is best-effort: Send swallows a non-nil error and still returns the
// persisted message (issue #757).
type Broadcaster interface {
	Publish(ctx context.Context, channel, eventType string, data map[string]any) error
}

// Notifier is the injected station-notification sink (v11 NotifyService::send).
// It is best-effort: Send swallows a non-nil error (v11 notifyRecipient catches
// Throwable and only logs).
type Notifier interface {
	Send(ctx context.Context, userID int64, typ, title, content string) error
}

// SendResult is the public representation of a freshly sent message, mirroring
// v11 send()'s return shape. CreatedAt is the stored time (the package keeps
// message timestamps as time.Time, same as Message.CreatedAt / MessageItem.
// CreatedAt); the SSE event carries its v11 `Y-m-d H:i:s` string form.
type SendResult struct {
	ID        int64
	FromUID   int64
	ToUID     int64
	Content   string
	IsRead    bool
	CreatedAt time.Time
}

// Settings is the pm settings view (pm_allow_stranger).
type Settings struct {
	AllowStranger bool
}

// SendService implements the D11 pm send-side gates and the block/settings
// slice.
type SendService struct {
	store   SendStore
	follow  FollowReader
	config  SendConfigProvider
	words   WordFilter
	xss     XSSFilter
	limiter RateLimiter
	bcast   Broadcaster
	notif   Notifier
	now     func() time.Time
}

// NewSendService returns a SendService backed by store and follow. Cross-cutting
// dependencies fall back to permissive no-ops when nil (a nil config disables
// the feature, a nil filter passes text through, a nil limiter never blocks, a
// nil broadcaster/notifier drop the side effect). store and follow must not be
// nil (they are the persistence and relationship reads). now defaults to
// time.Now and is overridable for tests.
func NewSendService(store SendStore, follow FollowReader, config SendConfigProvider, words WordFilter, xss XSSFilter, limiter RateLimiter, bcast Broadcaster, notif Notifier) *SendService {
	if config == nil {
		config = func() SendConfig { return SendConfig{} }
	}
	if words == nil {
		words = passFilter{}
	}
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if bcast == nil {
		bcast = noopBroadcaster{}
	}
	if notif == nil {
		notif = noopNotifier{}
	}
	return &SendService{
		store:   store,
		follow:  follow,
		config:  config,
		words:   words,
		xss:     xss,
		limiter: limiter,
		bcast:   bcast,
		notif:   notif,
		now:     time.Now,
	}
}

// Send implements POST /api/pm/messages. fromName is the sender's resolved
// display name (nick_name if non-empty else name), used only for the pm.new
// notification content; the caller resolves it from the authenticated user.
// The failure-branch order and the best-effort broadcast/notify mirror v11
// send() exactly (see the file header).
func (s *SendService) Send(ctx context.Context, fromID, toID int64, fromName, content, ip string) (*SendResult, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return nil, ErrPmDisabled
	}
	if fromID == toID {
		return nil, ErrValidationFailed
	}

	content = truncateRunes(content, ContentMaxLen)

	if !cfg.AllowStranger {
		mutual, err := s.follow.IsMutual(ctx, fromID, toID)
		if err != nil {
			return nil, err
		}
		if !mutual {
			return nil, ErrPmMutualRequired
		}
	}

	exists, toAllowStranger, err := s.store.LookupUser(ctx, toID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	blocked, err := s.store.IsBlocked(ctx, toID, fromID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrPmBlocked
	}

	if cfg.AllowStranger && !toAllowStranger {
		related, err := s.follow.HasFollowRelation(ctx, fromID, toID)
		if err != nil {
			return nil, err
		}
		if !related {
			return nil, ErrPmStrangerBlocked
		}
	}

	if err := s.limiter.Assert(pmSendDomain, "u:"+itoa(fromID), cfg.RateMax, cfg.RateWindow); err != nil {
		return nil, ErrTooManyRequests
	}

	filtered := s.words.Filter(content)
	if !filtered.Allowed {
		return nil, ErrWordFilterRejected
	}
	subject := content
	if s.xss != nil {
		subject = s.xss(content)
	}
	if s.words.HitsBlackKeyword(subject) {
		return nil, ErrWordFilterRejected
	}

	now := s.now()
	stored, err := s.store.InsertMessage(ctx, &Message{
		FromUID:   fromID,
		ToUID:     toID,
		Content:   filtered.Text,
		IP:        ip,
		IsRead:    false,
		Status:    StatusNormal,
		CreatedAt: now,
	})
	if err != nil {
		return nil, err
	}

	// issue #757: the message is already persisted; the broadcast and notify are
	// best-effort and must not fail the request. v11 SocialBroadcaster::publish
	// swallows errors and notifyRecipient catches Throwable; here the non-nil
	// returns are discarded.
	createdAtStr := now.Format(createdAtFormat)
	_ = s.bcast.Publish(ctx, "user:"+itoa(toID), EventTypePMReceived, map[string]any{
		"pm_id":      stored.ID,
		"from_uid":   fromID,
		"created_at": createdAtStr,
	})
	_ = s.notif.Send(ctx, toID, pmNewType, pmNewTitle, fromName+": "+truncateRunes(filtered.Text, notifyPreviewLen))

	return &SendResult{
		ID:        stored.ID,
		FromUID:   stored.FromUID,
		ToUID:     stored.ToUID,
		Content:   stored.Content,
		IsRead:    stored.IsRead,
		CreatedAt: stored.CreatedAt,
	}, nil
}

// Block implements POST /api/pm/blocks/{id}: self-block is validation_failed, a
// missing target is not_found, and a re-block is idempotent (the composite key
// upsert refreshes created_at, no duplicate row).
func (s *SendService) Block(ctx context.Context, userID, targetID int64) error {
	if userID == targetID {
		return ErrValidationFailed
	}
	exists, _, err := s.store.LookupUser(ctx, targetID)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return s.store.InsertBlock(ctx, userID, targetID)
}

// Unblock implements DELETE /api/pm/blocks/{id}. It is idempotent: deleting an
// absent row is a no-op success, matching v11's plain delete.
func (s *SendService) Unblock(ctx context.Context, userID, targetID int64) error {
	return s.store.DeleteBlock(ctx, userID, targetID)
}

// UpdateSettings implements PUT /api/pm/settings, persisting pm_allow_stranger
// and returning the new value.
func (s *SendService) UpdateSettings(ctx context.Context, userID int64, allowStranger bool) (*Settings, error) {
	if err := s.store.SetAllowStranger(ctx, userID, allowStranger); err != nil {
		return nil, err
	}
	return &Settings{AllowStranger: allowStranger}, nil
}

// createdAtFormat is the v11 `date('Y-m-d H:i:s')` layout for user_pm.created_at.
const createdAtFormat = "2006-01-02 15:04:05"

// truncateRunes returns the first n runes of s (mb_substr semantics), leaving s
// unchanged when it is already at most n runes long.
func truncateRunes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// itoa formats a non-negative int64 (ids here). Values are >= 0 by domain.
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// passFilter is the nil-word-filter fallback: everything passes unchanged.
type passFilter struct{}

func (passFilter) Filter(text string) FilterResult { return FilterResult{Allowed: true, Text: text} }
func (passFilter) HitsBlackKeyword(string) bool    { return false }

// noopLimiter is the nil-limiter fallback: never blocks.
type noopLimiter struct{}

func (noopLimiter) Assert(_, _ string, _, _ int) error { return nil }

// noopBroadcaster is the nil-broadcaster fallback: drops the event.
type noopBroadcaster struct{}

func (noopBroadcaster) Publish(context.Context, string, string, map[string]any) error {
	return nil
}

// noopNotifier is the nil-notifier fallback: drops the notification.
type noopNotifier struct{}

func (noopNotifier) Send(context.Context, int64, string, string, string) error { return nil }
