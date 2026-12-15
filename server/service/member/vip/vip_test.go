package vip

import (
	"reflect"
	"testing"
	"time"
)

// The expectations below are transcribed from v11
// UserAccessService::effectiveGroupIds / primaryGroupId and
// UserExpireVipService::run (read-only reference; not run), with synthetic
// data only.

// base is a fixed whole-second instant; nowVar derives sub-second variants.
var base = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func tp(sec int) *time.Time {
	t := base.Add(time.Duration(sec) * time.Second)
	return &t
}

func TestIsActiveTimingBoundary(t *testing.T) {
	// VIP is active only while vip_end_at is strictly after the whole second
	// containing now (PHP `(string)$vipEndAt > date('Y-m-d H:i:s')`).
	now := base.Add(500 * time.Millisecond) // 12:00:00.500 -> floor 12:00:00
	cases := []struct {
		name     string
		vipEndAt *time.Time
		now      time.Time
		want     bool
	}{
		{"nil is expired", nil, now, false},
		{"one second future active", tp(1), now, true},
		{"same second expired", tp(0), now, false},
		{"exact second expired", tp(0), base, false},
		{"past expired", tp(-1), now, false},
		{"sub-second now, future active", tp(1), base.Add(999 * time.Millisecond), true},
		{"sub-second now rolls into expiry second", tp(1), base.Add(1 * time.Second), false},
	}
	for _, c := range cases {
		if got := IsActive(c.vipEndAt, c.now); got != c.want {
			t.Errorf("IsActive(%v, %v) = %v, want %v", c.vipEndAt, c.now, got, c.want)
		}
	}
}

func TestEffectiveGroupIDs(t *testing.T) {
	now := base
	active := tp(1)
	expired := tp(-1)

	cases := []struct {
		name     string
		userID   uint32
		mapped   []uint16
		vipEndAt *time.Time
		want     []uint16
	}{
		{"guest ignores mappings and vip", 0, []uint16{2, 3}, active, []uint16{GuestGroupID}},
		{"guest with no mappings", 0, nil, nil, []uint16{GuestGroupID}},
		{"no mapping falls back to default", 42, nil, nil, []uint16{DefaultGroupID}},
		{"free groups always effective", 42, []uint16{1, 2}, nil, []uint16{1, 2}},
		{"default only", 42, []uint16{2}, expired, []uint16{2}},
		{"paid active kept", 42, []uint16{3}, active, []uint16{3}},
		{"paid expired falls back", 42, []uint16{3}, expired, []uint16{DefaultGroupID}},
		{"paid nil vip falls back", 42, []uint16{3}, nil, []uint16{DefaultGroupID}},
		{"mixed expired keeps free only", 42, []uint16{2, 3}, expired, []uint16{2}},
		{"mixed active keeps both", 42, []uint16{2, 3}, active, []uint16{2, 3}},
		{"multiple paid active kept", 42, []uint16{3, 4, 5}, active, []uint16{3, 4, 5}},
		{"multiple paid expired fall back", 42, []uint16{3, 4}, expired, []uint16{DefaultGroupID}},
		{"paid exact-boundary expired", 42, []uint16{3}, tp(0), []uint16{DefaultGroupID}},
	}
	for _, c := range cases {
		got := EffectiveGroupIDs(c.userID, c.mapped, c.vipEndAt, now)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: EffectiveGroupIDs(%d, %v, %v) = %v, want %v",
				c.name, c.userID, c.mapped, c.vipEndAt, got, c.want)
		}
	}
}

func TestEffectiveGroupIDsPreservesOrder(t *testing.T) {
	// Surviving ids keep their mapped order (v11 iterates the mapped list).
	got := EffectiveGroupIDs(42, []uint16{5, 2, 3}, tp(1), base)
	if !reflect.DeepEqual(got, []uint16{5, 2, 3}) {
		t.Fatalf("EffectiveGroupIDs order = %v, want [5 2 3]", got)
	}
}

func TestPrimaryGroupID(t *testing.T) {
	now := base
	active := tp(1)
	expired := tp(-1)

	cases := []struct {
		name     string
		userID   uint32
		mapped   []Mapping
		vipEndAt *time.Time
		want     uint16
	}{
		{"guest is group 1", 0, []Mapping{{GroupID: 3, Sort: 0}}, active, GuestGroupID},
		{"no mapping is default", 42, nil, nil, DefaultGroupID},
		{"free primary kept", 42, []Mapping{{GroupID: 2, Sort: 0}, {GroupID: 3, Sort: 1}}, active, 2},
		{"paid active primary kept", 42, []Mapping{{GroupID: 3, Sort: 0}, {GroupID: 2, Sort: 1}}, active, 3},
		{"paid expired primary falls back", 42, []Mapping{{GroupID: 3, Sort: 0}, {GroupID: 2, Sort: 1}}, expired, DefaultGroupID},
		{"min sort wins regardless of order", 42, []Mapping{{GroupID: 2, Sort: 1}, {GroupID: 3, Sort: 0}}, active, 3},
		{"sort tie takes first in input", 42, []Mapping{{GroupID: 4, Sort: 0}, {GroupID: 3, Sort: 0}}, active, 4},
	}
	for _, c := range cases {
		got := PrimaryGroupID(c.userID, c.mapped, c.vipEndAt, now)
		if got != c.want {
			t.Errorf("%s: PrimaryGroupID(%d, %v) = %d, want %d",
				c.name, c.userID, c.mapped, got, c.want)
		}
	}
}

func TestPrimaryGroupIDIgnoresGroupStatus(t *testing.T) {
	// Mirroring v11's code: primaryGroupId checks only EffectiveGroupIDs, so a
	// disabled (status=0) free group is still a valid primary. status filtering
	// belongs to the member/groups owner, not this slice.
	got := PrimaryGroupID(42, []Mapping{{GroupID: 2, Sort: 0}}, nil, base)
	if got != 2 {
		t.Fatalf("PrimaryGroupID = %d, want 2", got)
	}
}

func TestExpiredUserIDs(t *testing.T) {
	now := base
	active := tp(1)
	expired := tp(-1)
	lookup := map[uint32]*time.Time{
		1: active,
		2: expired,
		3: nil,
	}

	got := ExpiredUserIDs([]uint32{1, 2, 3, 4}, func(id uint32) *time.Time {
		if v, ok := lookup[id]; ok {
			return v
		}
		return nil // user 4 unknown -> nil vip -> expired
	}, now)
	want := []uint32{2, 3, 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpiredUserIDs = %v, want %v", got, want)
	}
}

func TestExpiredUserIDsEmptyAndNilLookup(t *testing.T) {
	if got := ExpiredUserIDs(nil, func(uint32) *time.Time { return tp(1) }, base); got != nil {
		t.Fatalf("ExpiredUserIDs(nil) = %v, want nil", got)
	}
	if got := ExpiredUserIDs([]uint32{1, 2}, nil, base); got != nil {
		t.Fatalf("ExpiredUserIDs(nil lookup) = %v, want nil", got)
	}
}

func TestExpiredUserIDsExactBoundaryExpired(t *testing.T) {
	// vip_end_at exactly at now is expired (`<=`), so it is selected.
	got := ExpiredUserIDs([]uint32{9}, func(uint32) *time.Time { return tp(0) }, base)
	if !reflect.DeepEqual(got, []uint32{9}) {
		t.Fatalf("ExpiredUserIDs boundary = %v, want [9]", got)
	}
}
