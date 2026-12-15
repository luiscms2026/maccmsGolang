package message

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
)

// TitleMaxLen is notify.title's column width in runes (v11 mb_strlen UTF-8).
const TitleMaxLen = 255

// PushTitleMaxLen / PushBodyMaxLen / PushURLMaxLen mirror the push_queue column
// widths used by v11 enqueueBroadcastPush: title/body 255 runes, url 512 bytes.
const (
	PushTitleMaxLen = 255
	PushBodyMaxLen  = 255
	PushURLMaxLen   = 512
)

// pushBodyTruncate is the Web Push body soft limit (120 runes) before the
// "..." ellipsis is appended.
const pushBodyTruncate = 120

// Service implements the D12 站内信写路径 slice: Send (targeted) and Broadcast.
type Service struct {
	store Store
	limit RateLimiter
	now   func() time.Time

	broadcastRateMax    int
	broadcastRateWindow int
}

// New returns a Service backed by store and limit. The broadcast rate limit
// defaults to the v11 config.notify defaults (3 per 60s).
func New(store Store, limit RateLimiter) *Service {
	return &Service{
		store:               store,
		limit:               limit,
		now:                 time.Now,
		broadcastRateMax:    DefaultBroadcastRateMax,
		broadcastRateWindow: DefaultBroadcastRateWindow,
	}
}

// Send writes a targeted notification to a member (userID > 0), mirroring v11
// adminCreate's targeted branch. The type must be registered (notify_type_invalid
// otherwise); title/content are trimmed + XSS-escaped and must be non-empty with
// an escaped title <= 255 runes; the link must pass the whitelist
// (validation_failed otherwise). also_push is only valid for broadcasts, so a
// targeted send with alsoPush is validation_failed.
//
// operatorID is the acting admin (audit context). The targeted write path does
// not rate-limit on it, matching v11 send().
func (s *Service) Send(ctx context.Context, operatorID, userID int64, typ, title, content, link string, alsoPush bool) (int64, error) {
	if userID <= 0 {
		// A targeted send requires a real member id; user_id<=0 is a broadcast.
		return 0, ErrValidationFailed
	}
	t, c, err := s.prepare(title, content)
	if err != nil {
		return 0, err
	}
	clean, ok := sanitizeLink(link)
	if !ok {
		return 0, ErrValidationFailed
	}
	if alsoPush {
		return 0, ErrValidationFailed
	}
	if !isRegisteredType(typ) {
		return 0, ErrNotifyTypeInvalid
	}
	return s.insert(ctx, userID, typ, t, c, clean)
}

// Broadcast writes one broadcast notification (user_id=0), mirroring v11
// adminCreate's broadcast branch. The type is a v10 short name (announce/
// activity) mapped through BroadcastTypes (notify_type_invalid otherwise);
// title/content and link pass the same validation as Send; then the broadcast
// fixed-window rate limit runs (notify_broadcast, admin:<adminID>, default 3
// per 60s; too_many_requests over the limit). A broadcast always writes exactly
// one notify row (no per-user copies). alsoPush enqueues one push_queue row
// (write only, no network).
func (s *Service) Broadcast(ctx context.Context, adminID int64, typ, title, content, link string, alsoPush bool) (int64, error) {
	t, c, err := s.prepare(title, content)
	if err != nil {
		return 0, err
	}
	clean, ok := sanitizeLink(link)
	if !ok {
		return 0, ErrValidationFailed
	}
	fullType, ok := resolveBroadcastType(typ)
	if !ok {
		return 0, ErrNotifyTypeInvalid
	}
	if err := s.limit.Assert(ctx, BroadcastRateDomain, adminIdentity(adminID), s.broadcastRateMax, s.broadcastRateWindow); err != nil {
		return 0, ErrTooManyRequests
	}
	id, err := s.insert(ctx, 0, fullType, t, c, clean)
	if err != nil {
		return 0, err
	}
	if alsoPush {
		// v11 enqueueBroadcastPush swallows enqueue failures: the broadcast row
		// is already committed and must not fail because push infra is down.
		_ = s.enqueuePush(ctx, t, c, clean)
	}
	return id, nil
}

// prepare trims + XSS-escapes the title/content and applies the empty / column
// width rules (v11 adminCreate). It returns validation_failed on an empty
// title/content or an escaped title longer than TitleMaxLen runes.
func (s *Service) prepare(title, content string) (string, string, error) {
	t := gbook.FilterXss(title)
	c := gbook.FilterXss(content)
	if t == "" || c == "" || utf8.RuneCountInString(t) > TitleMaxLen {
		return "", "", ErrValidationFailed
	}
	return t, c, nil
}

// insert writes one notify row and returns its id.
func (s *Service) insert(ctx context.Context, userID int64, typ, title, content, link string) (int64, error) {
	return s.store.InsertNotify(ctx, Notify{
		UserID:    userID,
		Type:      typ,
		Title:     title,
		Content:   content,
		IsRead:    false,
		Link:      link,
		CreatedAt: s.now().Format(TimeLayout),
	})
}

// enqueuePush derives the push_queue row from the already-filtered title/
// content/link and enqueues it (v11 enqueueBroadcastPush). The body collapses
// whitespace and is truncated to 120 runes + "..."; title/body are truncated to
// 255 runes and url to 512 bytes.
func (s *Service) enqueuePush(ctx context.Context, title, content, link string) error {
	body := collapseWhitespace(content)
	if utf8.RuneCountInString(body) > pushBodyTruncate {
		body = truncateRunes(body, pushBodyTruncate) + "..."
	}
	return s.store.EnqueuePush(ctx, PushQueueRow{
		Title: truncateRunes(title, PushTitleMaxLen),
		Body:  truncateRunes(body, PushBodyMaxLen),
		URL:   truncateBytes(link, PushURLMaxLen),
		Icon:  "",
	})
}

// adminIdentity builds the broadcast rate-limit identity `admin:<id>`.
func adminIdentity(adminID int64) string {
	return "admin:" + strconv.FormatInt(adminID, 10)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// whitespaceRunRe collapses runs of whitespace to a single space, mirroring
// v11 enqueueBroadcastPush's preg_replace('/\s+/u', ' ', ...). Go's \s is the
// ASCII set [\t\n\f\r ]; the difference from PHP's Unicode \s is negligible
// for the push body and is documented as an approximation.
var whitespaceRunRe = regexp.MustCompile(`\s+`)

func collapseWhitespace(s string) string {
	return strings.Trim(whitespaceRunRe.ReplaceAllString(s, " "), phpTrimChars)
}
