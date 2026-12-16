// The list/create/report business slice of the D11 danmaku package. It sits on
// top of the pure input-constraint slice in danmaku.go (ValidatePlayTime /
// ValidateText) and implements the three v11 DanmakuService front-end entry
// points the task names (app/common/service/social/DanmakuService.php):
//
//   - List / DPlayer: the one-shot per-episode pull of the status=1 rows for a
//     (vod_id, sid, nid) episode, ordered play_time ASC then id ASC, capped by
//     config.danmaku.pull_limit_default / pull_limit_max. DPlayer renders the
//     fixed-length tuple [play_time, type, color, author, text] where color is
//     the decimal form of the hex color and author is the member user_id (or
//     "0" for guests) — the exact v11 dplayer() contract.
//   - Create: the send path. config.danmaku.status gates the whole endpoint
//     (danmaku_disabled); config.danmaku.login rejects guests
//     (unauthenticated); the row is stored for (vod_id, sid, nid); audit=true
//     stores status=0 (hidden) and does NOT publish; audit=false (status=1)
//     publishes danmaku.created to room:dm:<vod>:<sid>:<nid> through the
//     injected Broadcaster, with the publish failure swallowed (logged, never
//     rolled back, never a 503) exactly like v11 SocialBroadcaster::publish().
//   - Report: requires login (unauthenticated); a missing target is not_found;
//     a target with status!=1 is Closed (maps to 404 in the adapter); the
//     24-hour per-(user,target) dedup is delegated to the injected RateLimiter
//     (v11 SocialRateLimiter::claimOnce), so a repeated report within 24h is
//     Duplicate and does not increment the report counter. A non-nil error
//     from ClaimOnce (Valkey unavailable) is fail-closed to too_many_requests.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface, the SSE publish through the Broadcaster
// interface and the 24h dedup through the RateLimiter interface, so a later
// GORM/Valkey/SSE adapter can wire the real `danmaku` table, the
// `danmaku_report_once` dedup key and the event publisher without editing this
// package. Tests run against synthetic in-memory doubles; no database, cache,
// network or real content is touched.
//
// Out of scope for this slice and left to the integrator: the send rate limit
// (config.danmaku.timespan -> SocialRateLimiter.assert on the send path), the
// optional per-IP report rate limit (config.danmaku.report_max, factory 0 =
// off), the `danmaku` dynamic record written for a member send
// (DynamicService), the admin list/audit/block/delete endpoints (V33293/V33363/
// V33410/V33452), the word-filter/black-keyword components behind the
// ContentFilter/XSSFilter contracts, and the socialws plugin gate the
// Broadcaster applies before actually publishing. Those layers wrap this slice
// in the HTTP adapter and map the returned machine codes 1:1 to responses.
package danmaku

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Machine codes for the list/create/report slice, mirroring v11 ErrorCode
// strings so the HTTP adapter maps them 1:1. CodeValidationFailed and
// CodeWordFilterRejected are shared with the input-constraint slice
// (danmaku.go); these are the new business-layer codes.
const (
	// CodeDanmakuDisabled mirrors v11 DanmakuDisabled (403): config.danmaku.status=false.
	CodeDanmakuDisabled = "danmaku_disabled"
	// CodeUnauthenticated mirrors v11 Unauthenticated (401): a guest sends or
	// reports while the endpoint requires login.
	CodeUnauthenticated = "unauthenticated"
	// CodeNotFound mirrors v11 NotFound (404): reporting a non-existent id.
	CodeNotFound = "not_found"
	// CodeTooManyRequests mirrors v11 TooManyRequests (429): the dedup
	// authority is unavailable (fail-closed, v11 claimOnce fail-closed).
	CodeTooManyRequests = "too_many_requests"
)

// Status is the two-state review state of a danmaku row, mirroring the
// `danmaku.status` column (0=屏蔽/待审, 1=正常). The public list only returns
// StatusApproved rows; like v11 comment/danmaku, the 0 state is shared by
// "pending review" and "blocked" and the two are indistinguishable on the row.
type Status int8

// The two danmaku.status states.
const (
	// StatusHidden is 0: 待审/屏蔽 (pending review or blocked).
	StatusHidden Status = 0
	// StatusApproved is 1: 正常 (visible on the public list).
	StatusApproved Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusHidden || s == StatusApproved
}

// Column/behaviour bounds mirroring v11 DanmakuService constants, the
// `danmaku` table migration (20260910000011_create_social_tables.php:50) and
// the config.danmaku factory defaults (ConfigService.php:1440).
const (
	// GuestNameMaxLen mirrors DanmakuService::GUEST_NAME_MAX_LEN: the rune cap
	// on a guest's submitted nickname.
	GuestNameMaxLen = 30
	// DefaultPullLimit mirrors config.danmaku.pull_limit_default (1000): the
	// limit used when List/DPlayer is called with limit<=0.
	DefaultPullLimit = 1000
	// MaxPullLimit mirrors config.danmaku.pull_limit_max (2000): the hard clamp
	// on List/DPlayer's limit.
	MaxPullLimit = 2000
	// DefaultColor is the fallback color when a submitted color fails the v10
	// whitelist (normalizeColor), mirroring v10 Danmaku::saveData().
	DefaultColor = "#FFFFFF"
	// ReportDedupTTL is the 24-hour per-(user,target) report dedup window
	// (v11 REPORT_DEDUP_TTL = 86400 seconds).
	ReportDedupTTL = 86400

	// ChannelPrefix is the SSE channel prefix for a danmaku episode room:
	// room:dm:<vod>:<sid>:<nid>.
	ChannelPrefix = "room:dm:"
	// EventTypeDanmakuCreated is the SSE event type published after a
	// status=1 (approved) create (v11 SseRegistry::EVENT_TYPE_DANMAKU_CREATED).
	EventTypeDanmakuCreated = "danmaku.created"

	// CreatedAtFormat is the v11 date('Y-m-d H:i:s') layout used for
	// danmaku.created_at.
	CreatedAtFormat = "2006-01-02 15:04:05"
)

// Danmaku is the minimal view of a danmaku row needed by the list/create/
// report rules, mirroring the `danmaku` table columns
// (database/migrations/20260910000011_create_social_tables.php:50).
type Danmaku struct {
	ID        int64   // danmaku.id (biginteger)
	VodID     int64   // danmaku.vod_id (the episode's film)
	SID       int32   // danmaku.sid (line index)
	NID       int32   // danmaku.nid (episode index)
	UserID    int64   // danmaku.user_id (0 = guest)
	UserName  string  // danmaku.user_name (display name snapshot)
	PlayTime  float64 // danmaku.play_time (seconds)
	Type      int8    // danmaku.type: 0=scroll 1=top 2=bottom
	Color     string  // danmaku.color (hex, includes #)
	Text      string  // danmaku.text
	IP        string  // danmaku.ip
	Status    Status  // danmaku.status
	Report    int32   // danmaku.report
	CreatedAt string  // danmaku.created_at
}

// DTO is the public representation of one danmaku row, mirroring v11
// DanmakuService::formatPublic (id, vod_id, sid, nid, user_id, user_name,
// play_time, type, color, text, created_at — no ip/status/report).
type DTO struct {
	ID        int64
	VodID     int64
	SID       int32
	NID       int32
	UserID    int64
	UserName  string
	PlayTime  float64
	Type      int8
	Color     string
	Text      string
	CreatedAt string
}

// DPlayerRow is the DPlayer-player fixed-length tuple, mirroring v11 dplayer()
// ([play_time, type, color, author, text]). The order is part of the public
// contract and must not be reordered:
//
//	[0] play_time float  — the film time point in seconds
//	[1] type      int    — 0=scroll 1=top 2=bottom
//	[2] color     int    — decimal color (hexColorToDecimal)
//	[3] author    string — the member user_id as a string, or "0" for guests
//	[4] text      string — the danmaku body
type DPlayerRow [5]any

// CreatedEvent is the SSE payload published after a status=1 create, mirroring
// v11 send()'s publish data {danmaku_id, time, type, color, author, text}
// (DanmakuService.php:230).
type CreatedEvent struct {
	DanmakuID int64
	Time      float64
	Type      int8
	Color     string
	Author    string
	Text      string
}

// ReportOutcome is the result of a report call, mirroring v11 ReportOutcome.
// Counted means the report counter was incremented; Duplicate means the same
// user already reported the target within 24h (no count, still a 204 success);
// Closed means the target exists but is not status=1 (the adapter maps it to
// 404).
type ReportOutcome int

// The three report outcomes.
const (
	ReportCounted ReportOutcome = iota
	ReportDuplicate
	ReportClosed
)

// Viewer is the minimal member identity needed by Create/Report. A nil
// *Viewer means an anonymous (guest) caller.
type Viewer struct {
	ID       int64
	Name     string // login name (user.name)
	NickName string // display nickname (user.nick_name)
}

// CreateRequest is the already-parsed send body. Name is the guest nickname
// and is ignored for members; Color is optional and normalized to
// DefaultColor when it fails the v10 whitelist.
type CreateRequest struct {
	VodID    int64
	SID      int32
	NID      int32
	PlayTime float64
	Type     int8
	Color    string
	Text     string
	Name     string
}

// Config is the resolved `danmaku` scope for one request, mirroring
// ConfigService::get('danmaku'). The zero value is a disabled feature
// (Enabled=false), so a nil provider never lets a list/create/report through.
type Config struct {
	// Enabled is danmaku.status: false returns ErrDanmakuDisabled on every
	// endpoint.
	Enabled bool
	// Audit is danmaku.audit: true stores new danmaku as status=0 (待审) and
	// does not publish; false stores status=1 (immediately visible) and
	// publishes.
	Audit bool
	// Login is danmaku.login: when true an anonymous (guest) sender is rejected
	// with unauthenticated.
	Login bool
	// MaxLength is danmaku.max_length: the text rune cap (<= TextColumnMax).
	MaxLength int
	// PullLimitDefault is danmaku.pull_limit_default (1000): the limit used
	// when List/DPlayer is called with limit<=0.
	PullLimitDefault int
	// PullLimitMax is danmaku.pull_limit_max (2000): the hard clamp on the
	// List/DPlayer limit.
	PullLimitMax int
}

// Repository is the persistence boundary for the danmaku slice. The integrator
// implements it against the `danmaku` table; tests use an in-memory
// implementation. List returns only StatusApproved rows, matching v11's public
// pull (status=1 only).
type Repository interface {
	// List returns the status=1 danmaku for an episode, ordered play_time ASC
	// then id ASC, limited to limit.
	List(ctx context.Context, vodID int64, sid, nid int32, limit int) ([]Danmaku, error)
	// Insert creates a danmaku row and returns it with its assigned id filled
	// in.
	Insert(ctx context.Context, d Danmaku) (*Danmaku, error)
	// FindStatus returns the status of the danmaku with the given id, or
	// found=false. It backs Report's existence and status checks.
	FindStatus(ctx context.Context, id int64) (Status, bool, error)
	// IncrReport increments the report counter by 1 for the given id, mirroring
	// v11 CounterBuffer::incr('danmaku_report', id, 'report', 1).
	IncrReport(ctx context.Context, id int64) error
}

// Broadcaster is the injected SSE publish sink (v11 SocialBroadcaster). After a
// status=1 create the service publishes the danmaku.created event carrying ev
// to the episode channel for vodID/sid/nid (EpisodeChannel). A non-nil error is
// swallowed by the service: it is logged and the already-written row is NOT
// rolled back, and the create still succeeds — v11 SocialBroadcaster::publish()
// eats the exception the same way (issue #757).
type Broadcaster interface {
	Publish(ctx context.Context, vodID int64, sid, nid int32, ev CreatedEvent) error
}

// RateLimiter is the injected dedup authority (v11 SocialRateLimiter). Report
// uses ClaimOnce for the 24-hour per-(user,target) dedup window. A non-nil
// error means the authority is unavailable and Report must fail closed rather
// than guess (v11 claimOnce fail-closed).
type RateLimiter interface {
	// ClaimOnce atomically claims a one-shot dedup key for ttlSec seconds and
	// reports whether this call won the claim: true = first claim within the
	// window (should count), false = already claimed (duplicate).
	ClaimOnce(ctx context.Context, domain, identity string, ttlSec int) (bool, error)
}

// Logger receives the human-readable log line the service emits when a publish
// fails. The zero value of a Service uses a no-op logger.
type Logger interface {
	Error(msg string)
}

// Service implements the D11 danmaku list / create / report slice.
type Service struct {
	repo      Repository
	broadcast Broadcaster
	limiter   RateLimiter
	words     ContentFilter
	xss       XSSFilter
	log       Logger
	config    func() Config
	now       func() time.Time
}

// New returns a Service backed by the given dependencies. Any nil dependency
// falls back to a permissive/disabled no-op: a nil config disables the feature,
// a nil broadcaster silently drops publishes, a nil limiter always grants the
// claim (no dedup), and a nil logger discards the swallow line. words may be
// nil (ValidateText skips the word-filter and black-keyword checks); xss is the
// injected HTML/XSS sanitizer passed to ValidateText. now defaults to time.Now.
func New(repo Repository, broadcast Broadcaster, limiter RateLimiter, words ContentFilter, xss XSSFilter, log Logger, config func() Config) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if broadcast == nil {
		broadcast = noopBroadcaster{}
	}
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if log == nil {
		log = noopLogger{}
	}
	return &Service{
		repo:      repo,
		broadcast: broadcast,
		limiter:   limiter,
		words:     words,
		xss:       xss,
		log:       log,
		config:    config,
		now:       time.Now,
	}
}

// cfg returns the normalized per-request config: numeric fields clamped into
// the v11 bounds. Booleans are passed through unchanged (the adapter supplies
// the resolved config.danmaku values; a zero config is a disabled feature).
func (s *Service) cfg() Config {
	c := s.config()
	if c.MaxLength <= 0 || c.MaxLength > TextColumnMax {
		c.MaxLength = TextColumnMax
	}
	if c.PullLimitDefault <= 0 || c.PullLimitDefault > MaxPullLimit {
		c.PullLimitDefault = DefaultPullLimit
	}
	if c.PullLimitMax <= 0 || c.PullLimitMax > MaxPullLimit {
		c.PullLimitMax = MaxPullLimit
	}
	return c
}

// List returns the status=1 danmaku for an episode (vodID, sid, nid), ordered
// play_time ASC then id ASC, capped by config.danmaku.pull_limit_*. limit<=0
// resolves to cfg.PullLimitDefault and is clamped into [1, cfg.PullLimitMax].
func (s *Service) List(ctx context.Context, vodID int64, sid, nid int32, limit int) ([]DTO, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return nil, &Error{Code: CodeDanmakuDisabled}
	}

	rows, err := s.repo.List(ctx, vodID, sid, nid, normalizePullLimit(limit, cfg))
	if err != nil {
		return nil, err
	}

	out := make([]DTO, len(rows))
	for i := range rows {
		out[i] = toDTO(&rows[i])
	}
	return out, nil
}

// DPlayer returns the status=1 danmaku for an episode in the DPlayer-player
// fixed-length tuple format [play_time, type, color, author, text]. It shares
// List's pull-limit and status=1 semantics; only the row shape differs.
func (s *Service) DPlayer(ctx context.Context, vodID int64, sid, nid int32, limit int) ([]DPlayerRow, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return nil, &Error{Code: CodeDanmakuDisabled}
	}

	rows, err := s.repo.List(ctx, vodID, sid, nid, normalizePullLimit(limit, cfg))
	if err != nil {
		return nil, err
	}

	out := make([]DPlayerRow, len(rows))
	for i := range rows {
		out[i] = toDPlayer(&rows[i])
	}
	return out, nil
}

// Create stores a new danmaku and, when it is immediately visible (audit
// false), publishes it. The order mirrors v11 send(): enabled gate → login gate
// → guest-name validation → text validation (ValidateText) → play_time
// validation (ValidatePlayTime) → type/color/episode validation → insert →
// publish only when status=1 (swallowed on failure). It returns the stored
// row's public DTO.
func (s *Service) Create(ctx context.Context, viewer *Viewer, ip string, req CreateRequest) (*DTO, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return nil, &Error{Code: CodeDanmakuDisabled}
	}

	if viewer == nil && cfg.Login {
		return nil, &Error{Code: CodeUnauthenticated}
	}

	guestName := ""
	if viewer == nil {
		name := strings.Trim(req.Name, phpTrimChars)
		if name == "" || utf8.RuneCountInString(name) > GuestNameMaxLen || hasDisallowedChar(name) {
			return nil, &Error{Code: CodeValidationFailed}
		}
		guestName = name
	}

	text, err := ValidateText(req.Text, cfg.MaxLength, s.words, s.xss)
	if err != nil {
		return nil, err
	}
	if err := ValidatePlayTime(req.PlayTime); err != nil {
		return nil, err
	}
	if req.Type < 0 || req.Type > 2 {
		return nil, &Error{Code: CodeValidationFailed}
	}
	if req.VodID <= 0 || req.SID < 0 || req.NID < 0 {
		return nil, &Error{Code: CodeValidationFailed}
	}

	status := StatusApproved
	if cfg.Audit {
		status = StatusHidden
	}

	created, err := s.repo.Insert(ctx, Danmaku{
		VodID:     req.VodID,
		SID:       req.SID,
		NID:       req.NID,
		UserID:    userID(viewer),
		UserName:  displayName(viewer, guestName),
		PlayTime:  req.PlayTime,
		Type:      req.Type,
		Color:     normalizeColor(req.Color),
		Text:      text,
		IP:        ip,
		Status:    status,
		Report:    0,
		CreatedAt: s.now().Format(CreatedAtFormat),
	})
	if err != nil {
		return nil, err
	}

	dto := toDTO(created)

	// issue #757: only an approved (status=1) row is published; a pending
	// (audit=true) row is never pushed, otherwise audit would be bypassed. A
	// publish failure is swallowed (log only) so it can never roll the write
	// back or surface as a 503.
	if status == StatusApproved {
		ev := CreatedEvent{
			DanmakuID: created.ID,
			Time:      created.PlayTime,
			Type:      created.Type,
			Color:     created.Color,
			Author:    created.UserName,
			Text:      created.Text,
		}
		if err := s.broadcast.Publish(ctx, req.VodID, req.SID, req.NID, ev); err != nil {
			s.log.Error("danmaku publish failed (row kept): " + err.Error())
		}
	}

	return &dto, nil
}

// Report records a report against a danmaku. The order mirrors v11 report():
// enabled gate → login gate → existence (not_found) → status (Closed) → 24h
// dedup (Duplicate) → count (Counted). The dedup is delegated to the injected
// RateLimiter; a non-nil error from ClaimOnce (authority unavailable) is
// fail-closed to too_many_requests.
func (s *Service) Report(ctx context.Context, id int64, viewer *Viewer) (ReportOutcome, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return 0, &Error{Code: CodeDanmakuDisabled}
	}

	if viewer == nil {
		return 0, &Error{Code: CodeUnauthenticated}
	}

	status, found, err := s.repo.FindStatus(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, &Error{Code: CodeNotFound}
	}
	if status != StatusApproved {
		return ReportClosed, nil
	}

	claimed, err := s.limiter.ClaimOnce(ctx, reportOnceDomain, reportOnceIdentity(viewer.ID, id), ReportDedupTTL)
	if err != nil {
		return 0, &Error{Code: CodeTooManyRequests}
	}
	if !claimed {
		return ReportDuplicate, nil
	}

	if err := s.repo.IncrReport(ctx, id); err != nil {
		return 0, err
	}

	return ReportCounted, nil
}

// reportOnceDomain is the Valkey dedup domain for the report-once window
// (v11 'danmaku_report_once').
const reportOnceDomain = "danmaku_report_once"

// reportOnceIdentity builds the dedup identity `u:<uid>:<id>` (v11
// 'u:' . $user->id . ':' . $id).
func reportOnceIdentity(userID, id int64) string {
	return "u:" + strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(id, 10)
}

// EpisodeChannel returns the SSE channel for a danmaku episode room:
// room:dm:<vodID>:<sid>:<nid>.
func EpisodeChannel(vodID int64, sid, nid int32) string {
	return ChannelPrefix + strconv.FormatInt(vodID, 10) + ":" + strconv.FormatInt(int64(sid), 10) + ":" + strconv.FormatInt(int64(nid), 10)
}

// normalizePullLimit resolves a List/DPlayer limit: <=0 uses
// cfg.PullLimitDefault, then clamps into [1, cfg.PullLimitMax] (v11
// max(1, min(limit, pull_limit_max))).
func normalizePullLimit(limit int, cfg Config) int {
	if limit <= 0 {
		limit = cfg.PullLimitDefault
	}
	if limit < 1 {
		limit = 1
	}
	if limit > cfg.PullLimitMax {
		limit = cfg.PullLimitMax
	}
	return limit
}

// toDTO builds the public representation of a stored row, mirroring v11
// formatPublic (no ip/status/report).
func toDTO(d *Danmaku) DTO {
	return DTO{
		ID:        d.ID,
		VodID:     d.VodID,
		SID:       d.SID,
		NID:       d.NID,
		UserID:    d.UserID,
		UserName:  d.UserName,
		PlayTime:  d.PlayTime,
		Type:      d.Type,
		Color:     d.Color,
		Text:      d.Text,
		CreatedAt: d.CreatedAt,
	}
}

// toDPlayer builds the DPlayer fixed-length tuple for a stored row, mirroring
// v11 dplayer() exactly (play_time float, type int, decimal color int, author
// = user_id string or "0", text string).
func toDPlayer(d *Danmaku) DPlayerRow {
	return DPlayerRow{
		d.PlayTime,
		int(d.Type),
		hexColorToDecimal(d.Color),
		dplayerAuthor(d.UserID),
		d.Text,
	}
}

// dplayerAuthor is the DPlayer author field: the member user_id as a string,
// or "0" for guests (v11 dplayer()).
func dplayerAuthor(userID int64) string {
	if userID > 0 {
		return strconv.FormatInt(userID, 10)
	}
	return "0"
}

// hexColorToDecimal converts a hex color string (#RRGGBB) to its decimal form,
// mirroring v11 hexdec(ltrim($hex, '#')). A non-hex string yields 0.
func hexColorToDecimal(hex string) int {
	s := strings.TrimPrefix(hex, "#")
	v, err := strconv.ParseInt(s, 16, 64)
	if err != nil {
		return 0
	}
	return int(v)
}

// colorRe is the v10 danmaku_color whitelist: `#` followed by 3-8 hex digits
// (#fff .. #ffffffff).
var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// normalizeColor applies the v10 Danmaku::saveData() color whitelist: a
// trimmed `#` + 3-8 hex-digit color is kept, anything else (including a
// missing/empty value) silently falls back to DefaultColor (#FFFFFF) — it is
// never a rejection.
func normalizeColor(color string) string {
	c := strings.TrimSpace(color)
	if colorRe.MatchString(c) {
		return c
	}
	return DefaultColor
}

// displayName is the stored user_name: the member signature (nick_name if
// non-empty else name) for members, the submitted guest name for guests.
func displayName(v *Viewer, guestName string) string {
	if v == nil {
		return guestName
	}
	if v.NickName != "" {
		return v.NickName
	}
	return v.Name
}

// userID returns the persisted user_id for a sender: 0 for guests.
func userID(v *Viewer) int64 {
	if v == nil {
		return 0
	}
	return v.ID
}

// hasDisallowedChar rejects invisible/control characters in a guest nickname,
// mirroring v11 FormatCharGuard::hasDisallowedChar (same rule as the chatroom
// and gbook guest-name gates).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// phpTrimChars is PHP trim()'s default character list (same as the gbook and
// chatroom guest-name gates).
const phpTrimChars = " \t\n\r\x00\x0B"

// noopBroadcaster is the nil-broadcaster fallback: publishes are dropped.
type noopBroadcaster struct{}

func (noopBroadcaster) Publish(context.Context, int64, int32, int32, CreatedEvent) error {
	return nil
}

// noopLimiter is the nil-limiter fallback: every claim is granted (no dedup).
type noopLimiter struct{}

func (noopLimiter) ClaimOnce(context.Context, string, string, int) (bool, error) {
	return true, nil
}

// noopLogger is the nil-logger fallback.
type noopLogger struct{}

func (noopLogger) Error(string) {}
