package sse

import "testing"

func TestIsValidChannelFormat(t *testing.T) {
	valid := []string{
		"user:42",
		"user:1",
		"user:999999999999999999", // 18 nines: largest legal id
		"room:vod:1001",
		"room:vod:1",
		"room:dm:1001:1:2",
		"room:dm:1001:0:0",
		"room:dm:999999999999999999:999999999:999999999",
	}
	invalid := []string{
		"",
		"user:0",                    // id must start [1-9]
		"user:042",                  // no leading zero
		"user:-1",                   // negative
		"user:9999999999999999999",  // 19 digits: overflow
		"room:foo:1001",             // unknown kind
		"room:vod:0",                // id must start [1-9]
		"room:vod",                  // missing id
		"room:dm:1001",              // single-segment dm is illegal
		"room:dm:1001:1",            // missing nid
		"room:dm:1001:1:2:3",        // extra segment
		"room:dm:1001:1000000000:1", // sid > 9 digits
		"user",                      // no id
		"room:VOD:1",                // uppercase kind
		"room:vod1:1",               // kind with digit is ok but not in whitelist
		"admin:1",                   // unknown shape
	}
	for _, ch := range valid {
		if !Registry.IsValidChannelFormat(ch) {
			t.Errorf("IsValidChannelFormat(%q) = false, want true", ch)
		}
	}
	for _, ch := range invalid {
		if Registry.IsValidChannelFormat(ch) {
			t.Errorf("IsValidChannelFormat(%q) = true, want false", ch)
		}
	}

	// Over-length: the 64-byte ceiling is defense-in-depth (all valid shapes
	// are shorter), so verify a >64-byte string is rejected outright.
	if Registry.IsValidChannelFormat(nines(MaxChannelLength + 1)) {
		t.Error("IsValidChannelFormat(over-length) = true, want false")
	}
}

func TestIsPersonalChannel(t *testing.T) {
	if !Registry.IsPersonalChannel("user:42") {
		t.Error("IsPersonalChannel(user:42) = false, want true")
	}
	if Registry.IsPersonalChannel("room:vod:42") {
		t.Error("IsPersonalChannel(room:vod:42) = true, want false")
	}
	if Registry.IsPersonalChannel("room:dm:42:1:2") {
		t.Error("IsPersonalChannel(room:dm:42:1:2) = true, want false")
	}
}

func TestPersonalChannelOwnerID(t *testing.T) {
	id, ok := Registry.PersonalChannelOwnerID("user:42")
	if !ok || id != 42 {
		t.Fatalf("PersonalChannelOwnerID(user:42) = (%d, %v), want (42, true)", id, ok)
	}
	if _, ok := Registry.PersonalChannelOwnerID("room:vod:42"); ok {
		t.Error("PersonalChannelOwnerID(room:vod:42) ok = true, want false")
	}
	if _, ok := Registry.PersonalChannelOwnerID("user:0"); ok {
		t.Error("PersonalChannelOwnerID(user:0) ok = true, want false")
	}
}

func TestIsValidEventType(t *testing.T) {
	for _, typ := range EventTypes {
		if !Registry.IsValidEventType(typ) {
			t.Errorf("IsValidEventType(%q) = false, want true", typ)
		}
	}
	for _, typ := range []string{"", "chat.message", "user.created", "system.resync"} {
		if Registry.IsValidEventType(typ) {
			t.Errorf("IsValidEventType(%q) = true, want false", typ)
		}
	}
}

func TestDanmakuChannel(t *testing.T) {
	got := Registry.DanmakuChannel(1001, 1, 2)
	if got != "room:dm:1001:1:2" {
		t.Fatalf("DanmakuChannel(1001,1,2) = %q, want room:dm:1001:1:2", got)
	}
	if !Registry.IsValidChannelFormat(got) {
		t.Fatalf("DanmakuChannel output %q must be valid", got)
	}
}

// nines returns a string of n '9' runes (helper for boundary tests).
func nines(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '9'
	}
	return string(b)
}
