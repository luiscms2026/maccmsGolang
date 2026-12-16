// Package gbook implements the D11 social slice for the guestbook (留言板):
// the submit path (field validation: guest name, content, rid; and the audit
// switch config.gbook.audit -> status 0/1), the public list visibility
// (status=1 rows plus a member's own pending/blocked rows), and the admin
// reply/approve/reject/delete operations. It mirrors v11 GbookService::store/
// list/reply/approve/reject/delete
// (app/common/service/social/GbookService.php:172,91,404,524,539,549) and its
// insertRow helper.
//
// The package is self-contained: persistence is expressed through the Store
// interface, the word filter and rate limiter are injected interfaces, and the
// per-request config is read through a provider func, so a later GORM/Valkey
// adapter can wire the `gbook` table and the shared WordFilter/SocialRateLimiter
// without touching this package. Tests run against the in-memory store with
// synthetic values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (kept for later slices): the member-centre
// listMine (cross-rid "my messages"), the admin list/detail/content-edit
// endpoints (adminList/adminShow/adminUpdate — the admin reply here never edits
// the body), report dedup and the legacy api.php/gbook/submit entry (issue
// #694/#1775). The v10 GbookText storage shape (double-escape on submit) is
// implemented in text.go.
package gbook

import "errors"

// Column/behaviour bounds mirroring v11 GbookService constants and the
// `gbook` table migration (20260910000011_create_social_tables.php).
const (
	// GuestNameMaxLen mirrors GbookService::GUEST_NAME_MAX_LEN: the rune cap
	// on a guest's submitted nickname (native endpoint only).
	GuestNameMaxLen = 60
	// NameColLen mirrors GbookService::NAME_COL_LEN: `gbook.name` column width,
	// measured on the escaped (post-storage) text.
	NameColLen = 60
	// ContentColLen mirrors GbookService::CONTENT_COL_LEN: `gbook.content`
	// column width, measured on the escaped (post-storage) text.
	ContentColLen = 1000
	// RidMax mirrors GbookService::RID_MAX: `gbook.rid` is int unsigned.
	RidMax = 4294967295
)

// DefaultGuestName is the fallback name for an anonymous submitter whose name
// is empty, mirroring v11 lang("social.visitor"). The integrator localizes it
// before constructing the service; the pure package uses the zh-Hans default.
var DefaultGuestName = "游客"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	CodeGbookDisabled             = "gbook_disabled"
	CodeValidationFailed          = "validation_failed"
	CodeUnauthenticated           = "unauthenticated"
	CodeWordFilterRejected        = "word_filter_rejected"
	CodeTooManyRequests           = "too_many_requests"
	CodeCaptchaInvalid            = "captcha_invalid"
	CodeCaptchaServiceUnavailable = "captcha_service_unavailable"
	CodeNotFound                  = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrGbookDisabled             = errors.New("gbook: gbook_disabled")
	ErrValidationFailed          = errors.New("gbook: validation_failed")
	ErrUnauthenticated           = errors.New("gbook: unauthenticated")
	ErrWordFilterRejected        = errors.New("gbook: word_filter_rejected")
	ErrTooManyRequests           = errors.New("gbook: too_many_requests")
	ErrCaptchaInvalid            = errors.New("gbook: captcha_invalid")
	ErrCaptchaServiceUnavailable = errors.New("gbook: captcha_service_unavailable")
	ErrNotFound                  = errors.New("gbook: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrGbookDisabled):
		return CodeGbookDisabled
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrUnauthenticated):
		return CodeUnauthenticated
	case errors.Is(err, ErrWordFilterRejected):
		return CodeWordFilterRejected
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrCaptchaInvalid):
		return CodeCaptchaInvalid
	case errors.Is(err, ErrCaptchaServiceUnavailable):
		return CodeCaptchaServiceUnavailable
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Config is the resolved `gbook` scope for one submit request. The zero value
// is a disabled board (Enabled=false), so a nil provider never lets a submit
// through. It is read fresh per request, mirroring ConfigService::get('gbook').
type Config struct {
	// Enabled is gbook.status: false returns ErrGbookDisabled before any other
	// check.
	Enabled bool
	// Login is gbook.login: when true an anonymous submitter is rejected with
	// ErrUnauthenticated.
	Login bool
	// Verify is gbook.verify: when true the captcha_id/captcha_code pair must
	// verify, else ErrCaptchaInvalid / ErrCaptchaServiceUnavailable.
	Verify bool
	// ContentMaxLen is gbook.content_max_len. 0 (factory value) means no
	// service-level length limit; only the ContentColLen column width still
	// applies after escaping.
	ContentMaxLen int
	// Timespan is gbook.timespan: the per-identity cooldown window in seconds
	// between two submits (v10 gbook_timespan cookie). A WindowSeconds override
	// in Store takes precedence.
	Timespan int
	// Audit is gbook.audit: true stores status=0 (待审), false stores status=1
	// (immediately visible).
	Audit bool
	// PageSize is gbook.pagesize: the default per_page for List when the caller
	// does not supply one. 0 (factory value) falls back to DefaultPageSize,
	// mirroring v11 GbookService::list()'s `$cfg['pagesize']` default.
	PageSize int
}

// Viewer is the minimal member identity needed by the submit slice. A nil
// *Viewer means an anonymous (guest) submitter.
type Viewer struct {
	ID       int64
	Name     string // login name (user.name)
	NickName string // display nickname (user.nick_name)
}

// Request is the already-parsed submit body. RID may be negative or out of
// range; it is normalized to 0 in that case (v11 insertRow).
type Request struct {
	RID         int64
	Name        string // guest nickname; ignored for members
	Content     string
	CaptchaID   string
	CaptchaCode string
}

// Row is the persisted `gbook` row produced by the submit path. Content and
// Name are the escaped (post-storage) text; Reply/RepliedAt are always empty
// for a new submit.
type Row struct {
	ID        int64
	RID       uint32
	UserID    int64
	Status    int8 // 0=待审/屏蔽, 1=通过
	Name      string
	IP        string
	Content   string
	Reply     string
	RepliedAt *string
	CreatedAt string
}

// DTO is the public representation of a newly created gbook row, mirroring
// v11 insertRow's return shape. Content is restored one level (GbookText::
// restore) so the frontend can render it raw.
type DTO struct {
	ID        int64
	RID       uint32
	UserID    int64
	UserName  string
	Content   string
	Status    int8
	Reply     string
	RepliedAt string // "" means null
	CreatedAt string
}
