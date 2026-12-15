package message

// This file ports v11 NotifyTypeRegistry (app/common/service/notify/
// NotifyTypeRegistry.php): the single source of truth for which notify.type
// values may be written. Broadcasts map v10 short names through BroadcastTypes;
// targeted sends must be one of the registered types. An unregistered type is
// rejected with notify_type_invalid before any write.

// registeredTypes is NotifyTypeRegistry::TYPES. system.broadcast and
// system.activity are also reachable via BroadcastTypes, but a targeted send
// may carry them directly too (they are registered).
var registeredTypes = map[string]struct{}{
	"comment.reply":     {},
	"comment.approved":  {},
	"pm.new":            {},
	"follow.new":        {},
	"system.broadcast":  {},
	"user.vip_expiring": {},
	"system.activity":   {},
	"trade.vip":         {},
	"trade.order":       {},
	"gbook.reply":       {},
	"points.register":   {},
}

// BroadcastTypes maps the v10 short names accepted by POST /admin/notifications
// with user_id=0 to their registered notify.type values
// (NotifyTypeRegistry::BROADCAST_TYPES). Only announce/activity are allowed;
// the request carries the short name and the stored type is the mapped value.
var BroadcastTypes = map[string]string{
	"announce": "system.broadcast",
	"activity": "system.activity",
}

// isRegisteredType reports whether typ is one of the registered notify.type
// values (NotifyTypeRegistry::isRegistered).
func isRegisteredType(typ string) bool {
	_, ok := registeredTypes[typ]
	return ok
}

// resolveBroadcastType maps a broadcast short name to its registered type and
// reports whether the short name is valid.
func resolveBroadcastType(short string) (string, bool) {
	full, ok := BroadcastTypes[short]
	return full, ok
}
