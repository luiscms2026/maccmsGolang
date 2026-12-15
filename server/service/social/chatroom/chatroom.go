// Package chatroom implements the D11 social chatroom slice: the send /
// incremental-pull / mute / unmute paths of v11 ChatroomService
// (app/common/service/social/ChatroomService.php), scoped to exactly the four
// behaviours the task names and nothing else.
//
//   - Send: no pre-submit review — a sent message is stored immediately with
//     status=1 (visible) because "先审后放" contradicts real-time push; the
//     mute gate is the Valkey TTL key `chatroom:mute:<uid>`; after the row is
//     written a `chat.message_created` event is published to `room:vod:<vod_id>`.
//     A publish failure is swallowed (logged, never rolled back, never a 503) —
//     v11 SocialBroadcaster::publish() eats the exception the same way.
//   - Pull: the `after_id` incremental fallback endpoint. after_id>0 returns
//     the status=1 rows with id>after_id ascending (no duplicates, no gaps);
//     after_id=0 (first load) returns the latest N rows flipped back to
//     ascending order (v10 Chatroom::getNewMessages, issue #818).
//   - Mute/Unmute: the Valkey TTL key is the sole authority for "is muted
//     right now"; the `chat_mute` table is an append-only audit ledger that
//     records exactly one `action='mute'` or `action='unmute'` row per
//     operation and never updates or deletes an existing row (stage-17
//     "audit only appends" rule).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface, the mute authority through the Cache
// (Valkey) interface, and the SSE publish through the Broadcaster interface, so
// a later GORM/Valkey/SSE adapter can wire the real `chat_message`/`chat_mute`
// tables, `chatroom:mute:*` keys and the event publisher without editing this
// package. Tests run against synthetic in-memory doubles; no database, cache,
// network or real content is touched.
//
// Out of scope for this slice and left to the integrator: the send rate limit
// (SocialRateLimiter domain `chatroom_send`, fail-closed 429), the read rate
// limit (`chatroom_read`, default off), the word filter / black-keyword gate
// (shared WordFilterService), the report endpoint, the admin
// list/audit/block/delete endpoints, the `chat` dynamic record written after a
// member send (DynamicService), and the socialws plugin gate that
// SocialBroadcaster applies before actually publishing. Those shared
// components wrap this slice in the HTTP adapter and map the returned machine
// codes 1:1 to responses.
package chatroom

import (
	"errors"
)

// Status is the two-state moderation state of a chat_message row: 0 = blocked
// (admin block), 1 = normal. Chatroom has no pre-submit review, so a sent
// message is always StatusNormal; block() flips it to StatusBlocked after the
// fact (the already-pushed SSE event cannot be retracted — only the pull
// endpoint and later queries stop returning it).
type Status int8

// The two chat_message.status states.
const (
	// StatusBlocked is 0: 屏蔽 (admin-blocked, invisible to everyone).
	StatusBlocked Status = 0
	// StatusNormal is 1: 正常 (visible).
	StatusNormal Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusBlocked || s == StatusNormal
}

// String returns a stable name for the status, used only in error/test output.
func (s Status) String() string {
	switch s {
	case StatusBlocked:
		return "blocked"
	case StatusNormal:
		return "normal"
	default:
		return "invalid"
	}
}

// Action is the type of a chat_mute audit-ledger row, mirroring the `action`
// column added by migration 20260917000002_add_action_to_chat_mute_table.php.
type Action string

// The two chat_mute.action values. The ledger only ever appends these; unmute
// never rewrites or deletes an earlier mute row.
const (
	// ActionMute is "mute": a member was muted for minutes.
	ActionMute Action = "mute"
	// ActionUnmute is "unmute": a member was manually unmuted (minutes=0,
	// expires_at=created_at).
	ActionUnmute Action = "unmute"
)

// Valid reports whether the action is one of the two defined values.
func (a Action) Valid() bool {
	return a == ActionMute || a == ActionUnmute
}

// Bounds mirroring v11 ChatroomService constants, the chatroom config factory
// defaults (ConfigService.php) and the chat_message/chat_mute migrations.
const (
	// GuestNameMaxLen mirrors ChatroomService::GUEST_NAME_MAX_LEN: the rune
	// cap on a guest's submitted nickname.
	GuestNameMaxLen = 30
	// ContentColLen is the chat_message.content column width (500), the hard
	// cap config.chatroom.max_length can never exceed.
	ContentColLen = 500
	// MaxMuteMinutes mirrors the ChatroomMuteValidate minutes upper bound:
	// 43200 minutes = 30 days.
	MaxMuteMinutes = 43200
	// DefaultMuteMinutes mirrors config.chatroom.mute_default_minutes (60).
	DefaultMuteMinutes = 60
	// HistoryLimitDefault mirrors config.chatroom.history_limit_default (50).
	HistoryLimitDefault = 50
	// HistoryLimitMax mirrors config.chatroom.history_limit_max (100).
	HistoryLimitMax = 100

	// MuteKeyPrefix is the Valkey key prefix for the mute authority:
	// chatroom:mute:<user_id>.
	MuteKeyPrefix = "chatroom:mute:"
	// RoomVodPrefix is the SSE channel prefix for a vod chatroom: room:vod:<vod_id>.
	RoomVodPrefix = "room:vod:"
	// EventTypeChatMessageCreated is the SSE event type published after a
	// successful send (v11 SseRegistry::EVENT_TYPE_CHAT_MESSAGE_CREATED).
	EventTypeChatMessageCreated = "chat.message_created"

	// CreatedAtFormat is the v11 `date('Y-m-d H:i:s')` layout used for
	// chat_message.created_at and chat_mute.created_at/expires_at.
	CreatedAtFormat = "2006-01-02 15:04:05"
)

// Message is the minimal view of a chat_message row needed by the send and
// pull rules, mirroring the `chat_message` table columns
// (database/migrations/20260910000011_create_social_tables.php:69).
type Message struct {
	ID        int64  // chat_message.id (biginteger)
	VodID     int64  // chat_message.vod_id (the room dimension; room=vod)
	UserID    int64  // chat_message.user_id (0 = guest)
	UserName  string // chat_message.user_name (display name snapshot)
	Content   string // chat_message.content
	IP        string // chat_message.ip
	Status    Status // chat_message.status: Send always inserts StatusNormal
	Report    int32  // chat_message.report (always 0 on send)
	CreatedAt string // chat_message.created_at (v11 date('Y-m-d H:i:s'))
}

// MessageDTO is the public representation of one chat_message, mirroring v11
// ChatroomService::formatPublic exactly (id, vod_id, user_id, user_name,
// content, created_at — no ip/status/report).
type MessageDTO struct {
	ID        int64
	VodID     int64
	UserID    int64
	UserName  string
	Content   string
	CreatedAt string
}

// MuteRow is one chat_mute audit-ledger row, mirroring the `chat_mute` table
// columns (database/migrations/20260917000001_create_chat_mute_table.php plus
// the `action` column from 20260917000002). The table is append-only.
type MuteRow struct {
	ID        int64  // chat_mute.id
	UserID    int64  // chat_mute.user_id (muted member)
	Action    Action // chat_mute.action: mute | unmute
	AdminID   int64  // chat_mute.admin_id (operator)
	Minutes   int    // chat_mute.minutes (0 for an unmute row)
	ExpiresAt string // chat_mute.expires_at (= created_at for an unmute row)
	CreatedAt string // chat_mute.created_at
}

// MuteDTO is the public representation of a mute/unmute result, mirroring v11
// mute() (`id,user_id,minutes,expires_at`) and unmute() (`id,user_id`).
// Minutes and ExpiresAt are zero/empty for an unmute result.
type MuteDTO struct {
	ID        int64
	UserID    int64
	Minutes   int
	ExpiresAt string
}

// Machine codes carried by this package's errors. They match the v11
// ErrorCode strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeChatroomDisabled mirrors v11 ChatroomDisabled (403): config.chatroom.status=false.
	CodeChatroomDisabled = "chatroom_disabled"
	// CodeUnauthenticated mirrors v11 Unauthenticated (401): a guest tries to
	// send while config.chatroom.login=true.
	CodeUnauthenticated = "unauthenticated"
	// CodeChatroomMuted mirrors v11 ChatroomMuted (403): a muted member sends.
	CodeChatroomMuted = "chatroom_muted"
	// CodeValidationFailed mirrors v11 ValidationFailed (422): empty/over-long
	// guest name, empty/over-long content, or an out-of-range mute minutes.
	CodeValidationFailed = "validation_failed"
	// CodeNotFound mirrors v11 NotFound (404): mute/unmute a non-existent user.
	CodeNotFound = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrChatroomDisabled = errors.New("chatroom: chatroom_disabled")
	ErrUnauthenticated  = errors.New("chatroom: unauthenticated")
	ErrChatroomMuted    = errors.New("chatroom: chatroom_muted")
	ErrValidationFailed = errors.New("chatroom: validation_failed")
	ErrNotFound         = errors.New("chatroom: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrChatroomDisabled):
		return CodeChatroomDisabled
	case errors.Is(err, ErrUnauthenticated):
		return CodeUnauthenticated
	case errors.Is(err, ErrChatroomMuted):
		return CodeChatroomMuted
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// MuteKey returns the Valkey authority key for a member: chatroom:mute:<userID>.
func MuteKey(userID int64) string {
	return MuteKeyPrefix + itoa(userID)
}

// RoomChannel returns the SSE channel for a vod room: room:vod:<vodID>.
func RoomChannel(vodID int64) string {
	return RoomVodPrefix + itoa(vodID)
}

// itoa is a tiny int64 formatter (values here are ids; no formatting flags
// needed).
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
