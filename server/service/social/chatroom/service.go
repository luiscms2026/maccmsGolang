package chatroom

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Repository is the persistence boundary for the chatroom slice. The
// integrator implements it against the `chat_message` and `chat_mute` tables
// and the `user` table (existence check); tests use the in-memory
// implementation in chatroom_test.go. Pull visibility is the adapter's
// responsibility: ListAfter and ListLatest return only status=1 rows.
type Repository interface {
	// InsertMessage inserts a chat_message row (the service always passes
	// Status=StatusNormal — chatroom has no pre-submit review) and returns it
	// with its assigned id filled in.
	InsertMessage(ctx context.Context, m Message) (*Message, error)
	// ListAfter returns the status=1 messages for vodID with id > afterID,
	// ordered id ascending, limited to limit. It backs the after_id>0
	// incremental branch (no duplicates, no gaps).
	ListAfter(ctx context.Context, vodID, afterID int64, limit int) ([]Message, error)
	// ListLatest returns the newest limit status=1 messages for vodID, ordered
	// id descending (highest id first). It backs the after_id=0 first-load
	// branch; the service flips the result back to ascending order.
	ListLatest(ctx context.Context, vodID int64, limit int) ([]Message, error)
	// UserExists reports whether the member id exists (v11 mute/unmute
	// assertUserExists). false maps to ErrNotFound.
	UserExists(ctx context.Context, userID int64) (bool, error)
	// AppendMute appends one chat_mute ledger row (action=mute|unmute) and
	// returns it with its assigned id. The ledger is append-only: the adapter
	// must never update or delete an existing row.
	AppendMute(ctx context.Context, m MuteRow) (*MuteRow, error)
}

// Cache is the injected Valkey authority for the mute state. It owns exactly
// the three TTL-key operations this slice needs; the key is
// chatroom:mute:<user_id> (MuteKey). "Is muted right now" is answered solely
// by this key's existence — the chat_mute table is never consulted at runtime
// (v11 class doc: the table is only a queryable audit ledger).
type Cache interface {
	// IsMuted reports whether the mute key exists (the member is currently
	// muted). A non-nil error means the authority is unavailable and Send must
	// fail rather than guess.
	IsMuted(ctx context.Context, userID int64) (bool, error)
	// SetMute sets the mute key with TTL ttlSec seconds (v11 SET ... EX).
	SetMute(ctx context.Context, userID int64, ttlSec int) error
	// DeleteMute deletes the mute key (v11 DEL). Deleting a missing key is a
	// no-op, so repeated unmute is idempotent.
	DeleteMute(ctx context.Context, userID int64) error
}

// Broadcaster is the injected SSE publish sink (v11 SocialBroadcaster). The
// service publishes a chat.message_created event to room:vod:<vod_id> after a
// successful send. A non-nil error is swallowed by the service: it is logged
// and the already-written message is NOT rolled back, and the send still
// succeeds — v11 SocialBroadcaster::publish() eats the exception the same way
// (issue #757: a publish failure must not turn an already-persisted request
// into a 503).
type Broadcaster interface {
	// Publish publishes the chat.message_created event carrying msg to the
	// room channel for vodID (RoomChannel).
	Publish(ctx context.Context, vodID int64, msg MessageDTO) error
}

// Logger receives the human-readable log line the service emits when a publish
// fails. The zero value of a Service uses a no-op logger.
type Logger interface {
	Error(msg string)
}

// Config is the resolved `chatroom` scope for one request, mirroring
// ConfigService::get('chatroom'). The zero value is a disabled room
// (Enabled=false), so a nil provider never lets a send or pull through.
type Config struct {
	// Enabled is chatroom.status: false returns ErrChatroomDisabled on send
	// and pull.
	Enabled bool
	// Login is chatroom.login: when true an anonymous (guest) sender is
	// rejected with ErrUnauthenticated.
	Login bool
	// MaxLength is chatroom.max_length: the content rune cap. Values <=0 fall
	// back to ContentColLen; values above ContentColLen are clamped down.
	MaxLength int
	// HistoryLimitDefault is chatroom.history_limit_default (50): the limit
	// used when Pull is called with limit<=0.
	HistoryLimitDefault int
	// HistoryLimitMax is chatroom.history_limit_max (100): the hard clamp on
	// Pull's limit.
	HistoryLimitMax int
	// MuteDefaultMinutes is chatroom.mute_default_minutes (60): the duration
	// used when Mute is called with minutes<=0.
	MuteDefaultMinutes int
}

// Viewer is the minimal member identity needed by Send. A nil *Viewer means an
// anonymous (guest) sender.
type Viewer struct {
	ID       int64
	Name     string // login name (user.name)
	NickName string // display nickname (user.nick_name)
}

// SendRequest is the already-parsed send body. Name is the guest nickname and
// is ignored for members.
type SendRequest struct {
	VodID   int64
	Name    string
	Content string
}

// Service implements the D11 chatroom send / pull / mute / unmute slice.
type Service struct {
	repo      Repository
	cache     Cache
	broadcast Broadcaster
	log       Logger
	config    func() Config
	now       func() time.Time
}

// New returns a Service backed by the given dependencies. Any nil dependency
// falls back to a permissive/disabled no-op: a nil config disables the room, a
// nil cache reports "not muted" and drops mute/unmute writes, a nil broadcaster
// silently drops publishes, and a nil logger discards the swallow line. now
// defaults to time.Now.
func New(repo Repository, cache Cache, broadcast Broadcaster, log Logger, config func() Config) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if cache == nil {
		cache = noopCache{}
	}
	if broadcast == nil {
		broadcast = noopBroadcaster{}
	}
	if log == nil {
		log = noopLogger{}
	}
	return &Service{
		repo:      repo,
		cache:     cache,
		broadcast: broadcast,
		log:       log,
		config:    config,
		now:       time.Now,
	}
}

// cfg returns the normalized per-request config: factory defaults filled and
// out-of-range values clamped into the v11 bounds.
func (s *Service) cfg() Config {
	c := s.config()
	if c.MaxLength <= 0 || c.MaxLength > ContentColLen {
		c.MaxLength = ContentColLen
	}
	if c.HistoryLimitDefault <= 0 || c.HistoryLimitDefault > HistoryLimitMax {
		c.HistoryLimitDefault = HistoryLimitDefault
	}
	if c.HistoryLimitMax <= 0 || c.HistoryLimitMax > HistoryLimitMax {
		c.HistoryLimitMax = HistoryLimitMax
	}
	if c.MuteDefaultMinutes <= 0 || c.MuteDefaultMinutes > MaxMuteMinutes {
		c.MuteDefaultMinutes = DefaultMuteMinutes
	}
	return c
}

// Send stores a chatroom message and publishes it. The order mirrors v11
// send(): enabled gate → login gate → mute gate (Valkey authority) → guest-name
// and content validation → insert (status=1, no pre-submit review) → publish
// (swallowed on failure). It returns the stored message's public DTO. On a
// publish failure the message is already persisted and the returned DTO is
// still the success result — only a log line is emitted.
func (s *Service) Send(ctx context.Context, viewer *Viewer, ip string, req SendRequest) (*MessageDTO, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return nil, ErrChatroomDisabled
	}

	if viewer == nil && cfg.Login {
		return nil, ErrUnauthenticated
	}

	if viewer != nil {
		muted, err := s.cache.IsMuted(ctx, viewer.ID)
		if err != nil {
			return nil, err
		}
		if muted {
			return nil, ErrChatroomMuted
		}
	}

	displayName := ""
	if viewer == nil {
		name := strings.Trim(req.Name, " \t\n\r\x00\x0B")
		if name == "" || utf8.RuneCountInString(name) > GuestNameMaxLen || hasDisallowedChar(name) {
			return nil, ErrValidationFailed
		}
		displayName = name
	} else {
		displayName = memberName(viewer)
	}

	if req.Content == "" || utf8.RuneCountInString(req.Content) > cfg.MaxLength {
		return nil, ErrValidationFailed
	}

	now := s.now().Format(CreatedAtFormat)
	created, err := s.repo.InsertMessage(ctx, Message{
		VodID:     req.VodID,
		UserID:    userID(viewer),
		UserName:  displayName,
		Content:   req.Content,
		IP:        ip,
		Status:    StatusNormal,
		Report:    0,
		CreatedAt: now,
	})
	if err != nil {
		return nil, err
	}

	dto := toDTO(created)

	// issue #757: the row is already written. A publish failure is swallowed
	// (log only) so it can never roll the write back or surface as a 503.
	if err := s.broadcast.Publish(ctx, req.VodID, dto); err != nil {
		s.log.Error("chatroom publish failed (message kept): " + err.Error())
	}

	return &dto, nil
}

// Pull returns the status=1 chatroom messages for vodID, mirroring v11 pull().
// afterID>0 is the incremental branch: id>afterID ascending (no duplicates, no
// gaps). afterID=0 is the first-load branch: the latest limit messages flipped
// back to ascending order. limit<=0 resolves to cfg.HistoryLimitDefault and is
// clamped to [1, cfg.HistoryLimitMax].
func (s *Service) Pull(ctx context.Context, vodID, afterID int64, limit int) ([]MessageDTO, error) {
	cfg := s.cfg()
	if !cfg.Enabled {
		return nil, ErrChatroomDisabled
	}

	limit = normalizeLimit(limit, cfg)

	var (
		rows []Message
		err  error
	)
	if afterID > 0 {
		rows, err = s.repo.ListAfter(ctx, vodID, afterID, limit)
	} else {
		rows, err = s.repo.ListLatest(ctx, vodID, limit)
		// ListLatest returns newest-first; v11 flips it back to ascending so the
		// first load reads like a normal chat transcript (issue #818).
		reverse(rows)
	}
	if err != nil {
		return nil, err
	}

	out := make([]MessageDTO, len(rows))
	for i := range rows {
		out[i] = toDTO(&rows[i])
	}
	return out, nil
}

// Mute mutes a member. The Valkey TTL key is set first and is the sole
// authority from that instant; the chat_mute row is then appended purely for
// audit. minutes<=0 resolves to cfg.MuteDefaultMinutes. It returns the ledger
// row's id, user_id, minutes and expires_at. If the ledger append fails the
// error is returned but the Valkey key is already set and the mute stays in
// effect (v11: "即使这行插入失败 Valkey key 仍独立生效").
func (s *Service) Mute(ctx context.Context, userID, adminID int64, minutes int) (*MuteDTO, error) {
	exists, err := s.repo.UserExists(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	cfg := s.cfg()
	if minutes <= 0 {
		minutes = cfg.MuteDefaultMinutes
	}
	if minutes > MaxMuteMinutes {
		return nil, ErrValidationFailed
	}
	ttlSec := minutes * 60

	if err := s.cache.SetMute(ctx, userID, ttlSec); err != nil {
		return nil, err
	}

	now := s.now()
	created, err := s.repo.AppendMute(ctx, MuteRow{
		UserID:    userID,
		Action:    ActionMute,
		AdminID:   adminID,
		Minutes:   minutes,
		ExpiresAt: now.Add(time.Duration(ttlSec) * time.Second).Format(CreatedAtFormat),
		CreatedAt: now.Format(CreatedAtFormat),
	})
	if err != nil {
		return nil, err
	}

	return &MuteDTO{
		ID:        created.ID,
		UserID:    userID,
		Minutes:   minutes,
		ExpiresAt: created.ExpiresAt,
	}, nil
}

// Unmute manually unmutes a member. The Valkey TTL key is deleted first and
// the unmute takes effect immediately (no need to wait out the TTL). The
// chat_mute ledger is append-only: it appends one action='unmute' row
// (minutes=0, expires_at=created_at) and never updates or deletes the earlier
// action='mute' row. It is idempotent — deleting a missing key is a no-op and
// the unmute row is still appended to honestly record the operator's action.
func (s *Service) Unmute(ctx context.Context, userID, adminID int64) (*MuteDTO, error) {
	exists, err := s.repo.UserExists(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	if err := s.cache.DeleteMute(ctx, userID); err != nil {
		return nil, err
	}

	now := s.now()
	created, err := s.repo.AppendMute(ctx, MuteRow{
		UserID:    userID,
		Action:    ActionUnmute,
		AdminID:   adminID,
		Minutes:   0,
		ExpiresAt: now.Format(CreatedAtFormat),
		CreatedAt: now.Format(CreatedAtFormat),
	})
	if err != nil {
		return nil, err
	}

	return &MuteDTO{
		ID:     created.ID,
		UserID: userID,
	}, nil
}

// normalizeLimit resolves a Pull limit: <=0 uses cfg.HistoryLimitDefault, then
// clamps into [1, cfg.HistoryLimitMax] (v11 max(1, min(limit, max))).
func normalizeLimit(limit int, cfg Config) int {
	if limit <= 0 {
		limit = cfg.HistoryLimitDefault
	}
	if limit < 1 {
		limit = 1
	}
	if limit > cfg.HistoryLimitMax {
		limit = cfg.HistoryLimitMax
	}
	return limit
}

// toDTO builds the public representation of a stored row, mirroring v11
// ChatroomService::formatPublic (id, vod_id, user_id, user_name, content,
// created_at — no ip/status/report).
func toDTO(m *Message) MessageDTO {
	return MessageDTO{
		ID:        m.ID,
		VodID:     m.VodID,
		UserID:    m.UserID,
		UserName:  m.UserName,
		Content:   m.Content,
		CreatedAt: m.CreatedAt,
	}
}

// memberName is the display name stored/sent on a member send: nick_name if
// non-empty, else login name (v11 `nick_name ?: name`).
func memberName(v *Viewer) string {
	if v == nil {
		return ""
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

// reverse flips a slice in place.
func reverse(rows []Message) {
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
}

// hasDisallowedChar rejects invisible/control characters in a guest nickname,
// mirroring v11 FormatCharGuard::hasDisallowedChar (same rule as the gbook
// guest-name gate).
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

// noopCache is the nil-cache fallback: nobody is muted, and mute/unmute writes
// are dropped.
type noopCache struct{}

func (noopCache) IsMuted(context.Context, int64) (bool, error) { return false, nil }
func (noopCache) SetMute(context.Context, int64, int) error    { return nil }
func (noopCache) DeleteMute(context.Context, int64) error      { return nil }

// noopBroadcaster is the nil-broadcaster fallback: publishes are dropped.
type noopBroadcaster struct{}

func (noopBroadcaster) Publish(context.Context, int64, MessageDTO) error { return nil }

// noopLogger is the nil-logger fallback.
type noopLogger struct{}

func (noopLogger) Error(string) {}
