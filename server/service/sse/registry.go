// Package sse implements the D11 SSE real-time push infrastructure: channel
// whitelist format validation, per-channel authorization, global monotonic
// event ids, per-channel replay windows, Valkey Pub/Sub fan-out and the
// lease-based per-node connection limiter. Semantics mirror the v11 SSE task
// pack (app/common/service/sse/SseRegistry.php, SseHub.php, EventPublisher.php,
// EventWindow.php, SseConnectionLimiter.php) and docs/contracts/sse.md.
//
// The package is split into a pure, fully-testable core (SseRegistry,
// EventWindow, EventPublisher, SseConnectionLimiter, SseHub) and a single
// Valkey seam (the Store interface). The production ValkeyStore is backed by
// go-redis and mirrors the in-memory MemStore semantics via Lua; synthetic
// tests run against MemStore and a scripted subscription source, so no real
// Valkey, database or network is required.
package sse

import (
	"regexp"
	"strconv"
	"strings"
)

// Channel and event naming limits, mirroring SseRegistry.
const (
	// MaxChannelLength is the per-channel name byte ceiling (prefix included).
	MaxChannelLength = 64
	// MaxChannelsPerConnection caps how many channels one SSE connection may
	// subscribe to at once.
	MaxChannelsPerConnection = 16
	// MaxIDDigits is the decimal digit ceiling for an entity id segment
	// ([1-9][0-9]{0,17}): 18 digits is guaranteed to fit an int64, so any
	// string matching the format converts without overflow (independent review
	// P3-1). v11 entities never approach this magnitude.
	MaxIDDigits = 18
)

// Event types, mirroring SseRegistry::EVENT_TYPES.
const (
	// EventTypeResyncRequired is the degradation marker emitted when a
	// Last-Event-ID replay point has rolled out of the window.
	EventTypeResyncRequired = "system.resync_required"
	// EventTypeDiagnosticTick is the 9A self-test placeholder event type.
	EventTypeDiagnosticTick = "system.diagnostic_tick"
	// EventTypePMReceived is the private-message arrival reminder.
	EventTypePMReceived = "pm.received"
	// EventTypeChatMessageCreated is the chatroom message event.
	EventTypeChatMessageCreated = "chat.message_created"
	// EventTypeNotifyCreated is the directed-notification reminder.
	EventTypeNotifyCreated = "notify.created"
	// EventTypeDanmakuCreated is the danmaku (per-episode) event.
	EventTypeDanmakuCreated = "danmaku.created"
	// EventTypeDynamicsCreated is the public dynamic fan-out event.
	EventTypeDynamicsCreated = "dynamics.created"
	// EventTypeFollowCreated is the follow (to the followed user) event.
	EventTypeFollowCreated = "follow.created"
)

// RoomKinds is the whitelist of `room:<kind>:<id>` kinds. v11 9A declares only
// `vod` (the chatroom/danmaku room dimension is the film).
var RoomKinds = []string{"vod"}

// EventTypes is the complete set of legal event types. EventPublisher.Publish
// validates against it so a typo'd event type never silently publishes.
var EventTypes = []string{
	EventTypeResyncRequired,
	EventTypeDiagnosticTick,
	EventTypePMReceived,
	EventTypeChatMessageCreated,
	EventTypeNotifyCreated,
	EventTypeDanmakuCreated,
	EventTypeDynamicsCreated,
	EventTypeFollowCreated,
}

// Channel name shapes (mirrors SseRegistry regexes). All ids are positive
// decimal integers with no leading zero and at most MaxIDDigits digits.
var (
	// personalChannelRe matches `user:<id>`.
	personalChannelRe = regexp.MustCompile(`^user:([1-9][0-9]{0,17})$`)
	// roomChannelRe matches `room:<kind>:<id>`; kind must then pass RoomKinds.
	roomChannelRe = regexp.MustCompile(`^room:([a-z][a-z0-9_]{0,23}):([1-9][0-9]{0,17})$`)
	// danmakuChannelRe matches `room:dm:<vod>:<sid>:<nid>` (sid/nid non-negative,
	// up to 9 digits; vod up to 18 digits). `dm` is not in RoomKinds on purpose:
	// the single-segment `room:dm:<id>` shape is not legal.
	danmakuChannelRe = regexp.MustCompile(`^room:dm:[1-9][0-9]{0,17}:(?:0|[1-9][0-9]{0,8}):(?:0|[1-9][0-9]{0,8})$`)
)

// SseRegistry is the single authoritative definition of channel naming and
// event types. It is a stateless namespace (no fields); callers reference it
// for clarity. All methods validate format only — personal-channel *ownership*
// is the authorization layer's job (SseHub.authorizeChannels), not format
// validation's.
type SseRegistry struct{}

// IsValidChannelFormat reports whether ch satisfies the channel whitelist
// (empty and over-length channels are rejected). It does not check personal
// channel ownership.
func (SseRegistry) IsValidChannelFormat(ch string) bool {
	if ch == "" || len(ch) > MaxChannelLength {
		return false
	}
	// Danmaku per-episode room first (its shape is separate from room:<kind>:<id>).
	if danmakuChannelRe.MatchString(ch) {
		return true
	}
	if personalChannelRe.MatchString(ch) {
		return true
	}
	if m := roomChannelRe.FindStringSubmatch(ch); m != nil {
		for _, kind := range RoomKinds {
			if kind == m[1] {
				return true
			}
		}
	}
	return false
}

// IsPersonalChannel reports whether ch is a `user:<id>` personal channel.
func (SseRegistry) IsPersonalChannel(ch string) bool {
	return strings.HasPrefix(ch, "user:")
}

// PersonalChannelOwnerID returns the owner id of a `user:<id>` channel. Callers
// must have already passed IsValidChannelFormat; malformed input yields ok=false.
func (SseRegistry) PersonalChannelOwnerID(ch string) (id int64, ok bool) {
	m := personalChannelRe.FindStringSubmatch(ch)
	if m == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// IsValidEventType reports whether typ is a registered event type.
func (SseRegistry) IsValidEventType(typ string) bool {
	for _, t := range EventTypes {
		if t == typ {
			return true
		}
	}
	return false
}

// DanmakuChannel renders a per-episode danmaku room name, mirroring
// SseRegistry::danmakuChannel().
func (SseRegistry) DanmakuChannel(vodID, sid, nid int64) string {
	return "room:dm:" + strconv.FormatInt(vodID, 10) + ":" + strconv.FormatInt(sid, 10) + ":" + strconv.FormatInt(nid, 10)
}

// Registry is a shared SseRegistry value for convenient call sites.
var Registry SseRegistry
