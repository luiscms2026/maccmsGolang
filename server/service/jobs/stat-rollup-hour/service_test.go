package statrolluphour

import (
	"context"
	"errors"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// ——— resolveHourBucket ———

func TestResolveHourBucket(t *testing.T) {
	now := time.Date(2026, 12, 15, 14, 35, 0, 0, time.Local)

	cases := []struct {
		name string
		at   string
		want string
	}{
		{"empty defaults to last complete hour", "", "2026-12-15 13:00:00"},
		{"H:i truncates minutes", "2026-09-20 13:45", "2026-09-20 13:00:00"},
		{"H:i on the hour", "2026-09-20 13:00", "2026-09-20 13:00:00"},
		{"H:i:s truncates to hour", "2026-09-20 13:45:30", "2026-09-20 13:00:00"},
		{"H:i:s on the hour", "2026-09-20 13:00:00", "2026-09-20 13:00:00"},
		{"midnight boundary", "2026-09-20 00:00", "2026-09-20 00:00:00"},
	}
	for _, tc := range cases {
		got, err := resolveHourBucket(now, tc.at)
		if err != nil {
			t.Fatalf("%s: resolveHourBucket(%q) err = %v, want nil", tc.name, tc.at, err)
		}
		if got != tc.want {
			t.Fatalf("%s: resolveHourBucket(%q) = %q, want %q", tc.name, tc.at, got, tc.want)
		}
	}
}

func TestResolveHourBucketInvalid(t *testing.T) {
	now := time.Date(2026, 12, 15, 14, 35, 0, 0, time.Local)
	for _, bad := range []string{
		"2026-09-20",           // missing time
		"2026/09/20 13:00",     // wrong separator
		"2026-02-30 13:00",     // impossible date
		"13:00",                // missing date
		"not-a-time",           // garbage
		"2026-09-20 25:00",     // hour out of range
		"2026-09-20 13:60",     // minute out of range
		"2026-09-20 13:00:99",  // second out of range
		"2026-09-20 13:00:00x", // trailing garbage
	} {
		if _, err := resolveHourBucket(now, bad); err != ErrInvalidReference {
			t.Fatalf("resolveHourBucket(now, %q) err = %v, want ErrInvalidReference", bad, err)
		}
	}
}

// ——— RollupHour over MemoryStore ———

// seedRollupFixtures inserts a synthetic window with known aggregates:
//
//	window = [2026-09-20 13:00:00, 14:00:00)
//	sessions (started_at in window):
//	  s1 visitor=v1 device=mobile  → 2 PVs (not bounce)
//	  s2 visitor=v1 device=mobile  → 1 PV  (bounce)
//	  s3 visitor=v2 device=desktop → 1 PV  (bounce)
//	  s4 visitor="" device=""      → 0 PVs (bounce; empty visitor_id excluded from UV)
//	PVs in window: s1×2 + s2×1 + s3×1 = 4
//	UV = {v1, v2} = 2 (v1 counted once across s1+s2)
//	session_count = 4
//	bounce = s2,s3,s4 = 3 (s1 has 2 PVs)
//	events in window: play×2, click×1
func seedRollupFixtures(m *MemoryStore) {
	m.SeedSession("s1", "v1", "mobile", "2026-09-20 13:05:00")
	m.SeedSession("s2", "v1", "mobile", "2026-09-20 13:20:00")
	m.SeedSession("s3", "v2", "desktop", "2026-09-20 13:40:00")
	m.SeedSession("s4", "", "", "2026-09-20 13:55:00")
	// One session outside the window (must not count).
	m.SeedSession("s5", "v9", "desktop", "2026-09-20 14:05:00")

	m.SeedPV("s1", "v1", "2026-09-20 13:06:00")
	m.SeedPV("s1", "v1", "2026-09-20 13:07:00")
	m.SeedPV("s2", "v1", "2026-09-20 13:21:00")
	m.SeedPV("s3", "v2", "2026-09-20 13:41:00")
	// One PV outside the window.
	m.SeedPV("s5", "v9", "2026-09-20 14:06:00")

	m.SeedEvent("play", "2026-09-20 13:10:00")
	m.SeedEvent("play", "2026-09-20 13:30:00")
	m.SeedEvent("click", "2026-09-20 13:45:00")
	m.SeedEvent("play", "2026-09-20 14:10:00") // outside window
}

func TestRollupHourComputesAndPersists(t *testing.T) {
	m := NewMemoryStore()
	seedRollupFixtures(m)
	svc := New(m, WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
	}))

	res, err := svc.RollupHour(ctx(), "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("RollupHour: %v", err)
	}

	if res.BucketStart != "2026-09-20 13:00:00" {
		t.Errorf("BucketStart = %q, want 2026-09-20 13:00:00", res.BucketStart)
	}
	if res.PVCount != 4 {
		t.Errorf("PVCount = %d, want 4", res.PVCount)
	}
	if res.SessionCount != 4 {
		t.Errorf("SessionCount = %d, want 4", res.SessionCount)
	}
	if res.UVCount != 2 {
		t.Errorf("UVCount = %d, want 2", res.UVCount)
	}
	if res.BounceSessionCount != 3 {
		t.Errorf("BounceSessionCount = %d, want 3", res.BounceSessionCount)
	}
	if len(res.EventCounts) != 2 || res.EventCounts["play"] != 2 || res.EventCounts["click"] != 1 {
		t.Errorf("EventCounts = %v, want {play:2 click:1}", res.EventCounts)
	}

	// Persisted stat_hour row matches the returned result.
	got, ok := m.Hour("2026-09-20 13:00:00")
	if !ok {
		t.Fatal("stat_hour row not persisted")
	}
	if got.PVCount != 4 || got.SessionCount != 4 || got.UVCount != 2 || got.BounceSessionCount != 3 {
		t.Errorf("persisted metrics = %+v, want pv=4 session=4 uv=2 bounce=3", got)
	}
	if got.EventCounts["play"] != 2 || got.EventCounts["click"] != 1 {
		t.Errorf("persisted event_counts = %v, want {play:2 click:1}", got.EventCounts)
	}

	// Persisted dims: one all row + device rows (mobile, desktop).
	dims := m.HourDimsAt("2026-09-20 13:00:00")
	if len(dims) != 3 {
		t.Fatalf("hour dims = %d rows, want 3 (all + mobile + desktop)", len(dims))
	}
	if dims[0].DimType != "all" || dims[0].DimKey != "" {
		t.Errorf("dim[0] = %+v, want all", dims[0])
	}
	if dims[0].PVCount != 4 || dims[0].UVCount != 2 || dims[0].SessionCount != 3 {
		t.Errorf("all dim = %+v, want pv=4 uv=2 session=3", dims[0])
	}
	byKey := map[string]DimRow{}
	for _, d := range dims[1:] {
		byKey[d.DimKey] = d
	}
	if d := byKey["mobile"]; d.PVCount != 3 || d.UVCount != 1 || d.SessionCount != 2 {
		t.Errorf("mobile dim = %+v, want pv=3 uv=1 session=2", d)
	}
	if d := byKey["desktop"]; d.PVCount != 1 || d.UVCount != 1 || d.SessionCount != 1 {
		t.Errorf("desktop dim = %+v, want pv=1 uv=1 session=1", d)
	}
}

func TestRollupHourReplayIdempotent(t *testing.T) {
	m := NewMemoryStore()
	seedRollupFixtures(m)
	svc := New(m, WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
	}))

	if _, err := svc.RollupHour(ctx(), "2026-09-20 13:00"); err != nil {
		t.Fatalf("first RollupHour: %v", err)
	}
	if _, err := svc.RollupHour(ctx(), "2026-09-20 13:00"); err != nil {
		t.Fatalf("replay RollupHour: %v", err)
	}

	if m.HourBucketCount() != 1 {
		t.Fatalf("hour bucket count = %d, want exactly 1 after replay", m.HourBucketCount())
	}
	if dims := m.HourDimsAt("2026-09-20 13:00:00"); len(dims) != 3 {
		t.Fatalf("dims after replay = %d rows, want 3 (no duplicates)", len(dims))
	}
}

func TestRollupHourDefaultBucket(t *testing.T) {
	m := NewMemoryStore()
	// Seed a PV in the 13:00 hour only.
	m.SeedPV("s1", "v1", "2026-09-20 13:30:00")
	m.SeedSession("s1", "v1", "mobile", "2026-09-20 13:30:00")
	svc := New(m, WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 15, 0, 0, time.Local)
	}))

	res, err := svc.RollupHour(ctx(), "")
	if err != nil {
		t.Fatalf("RollupHour default: %v", err)
	}
	if res.BucketStart != "2026-09-20 13:00:00" {
		t.Fatalf("default bucket = %q, want 2026-09-20 13:00:00 (last complete hour)", res.BucketStart)
	}
	if res.PVCount != 1 {
		t.Errorf("default bucket PVCount = %d, want 1", res.PVCount)
	}
}

func TestRollupHourInvalidReference(t *testing.T) {
	m := NewMemoryStore()
	svc := New(m)
	if _, err := svc.RollupHour(ctx(), "not-a-time"); err != ErrInvalidReference {
		t.Fatalf("RollupHour(invalid --at) err = %v, want ErrInvalidReference", err)
	}
}

func TestRollupHourStoreNotWired(t *testing.T) {
	svc := New(nil)
	if _, err := svc.RollupHour(ctx(), ""); err != ErrStoreNotWired {
		t.Fatalf("RollupHour(nil store) err = %v, want ErrStoreNotWired", err)
	}
}

// failStore fails every operation, simulating an infrastructure outage.
type failStore struct{}

func (failStore) Metrics(context.Context, string, string) (Metrics, error) {
	return Metrics{}, errors.New("db down")
}
func (failStore) HourDims(context.Context, string, string) ([]DimRow, error) {
	return nil, errors.New("db down")
}
func (failStore) UpsertHour(context.Context, string, Metrics, []DimRow) error {
	return errors.New("db down")
}

func TestRollupHourStoreFailurePropagates(t *testing.T) {
	svc := New(failStore{})
	if _, err := svc.RollupHour(ctx(), ""); err == nil {
		t.Fatal("RollupHour(store failure) returned nil error, want a visible failure")
	}
}

// bumpRecorder records the bumped domain; bumpErr forces a failure.
type bumpRecorder struct {
	domain  string
	bumpErr error
}

func (b *bumpRecorder) BumpDomain(_ context.Context, domain string) error {
	b.domain = domain
	return b.bumpErr
}

func TestRollupHourBumpDomainOnSuccess(t *testing.T) {
	m := NewMemoryStore()
	seedRollupFixtures(m)
	b := &bumpRecorder{}
	svc := New(m, WithBumper(b), WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
	}))

	if _, err := svc.RollupHour(ctx(), "2026-09-20 13:00"); err != nil {
		t.Fatalf("RollupHour: %v", err)
	}
	if b.domain != CacheDomain {
		t.Errorf("bumped domain = %q, want %q", b.domain, CacheDomain)
	}
}

func TestRollupHourBumpFailurePropagates(t *testing.T) {
	m := NewMemoryStore()
	seedRollupFixtures(m)
	b := &bumpRecorder{bumpErr: errors.New("valkey down")}
	svc := New(m, WithBumper(b), WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
	}))

	if _, err := svc.RollupHour(ctx(), "2026-09-20 13:00"); err == nil {
		t.Fatal("RollupHour(bump failure) returned nil error, want a visible failure (fail-closed)")
	}
	// The DB write already committed (v11 bumps after commit); the aggregate
	// must still be present so a retry converges.
	if _, ok := m.Hour("2026-09-20 13:00:00"); !ok {
		t.Error("stat_hour row missing after bump failure; commit must precede bump")
	}
}

// ——— Handler ———

func TestHandlerRunSuccessOutput(t *testing.T) {
	m := NewMemoryStore()
	seedRollupFixtures(m)
	h := NewHandler(m, WithClock(func() time.Time {
		return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local)
	}))

	out, err := h.Run(ctx(), "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "已计算 hour 聚合（bucket=2026-09-20 13:00:00）：pv=4 uv=2 session=4 bounce=3 events=2"
	if out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
}

func TestHandlerRunInvalidAt(t *testing.T) {
	h := NewHandler(NewMemoryStore())
	if _, err := h.Run(ctx(), "garbage"); err != ErrInvalidReference {
		t.Fatalf("Run(invalid --at) err = %v, want ErrInvalidReference", err)
	}
}
