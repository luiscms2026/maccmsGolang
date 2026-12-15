package access

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// The expectations below are transcribed from v11 UserAccessService::groupAllows
// / ::isAllowed (read-only reference; not run), with synthetic data only.

// ts parses a `Y-m-d H:i:s` value in UTC into a second-precision time.Time.
func ts(v string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", v)
	if err != nil {
		panic(err)
	}
	return t
}

// col grants every action column (1..5) for a key — the "install everything
// open" shape of v11 DefaultUserGroupSeed::POPEDOM_ALL.
func allColumns() map[int]bool {
	return map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}
}

// playOnly grants only the play column (3).
func playOnly() map[int]bool {
	return map[int]bool{3: true}
}

// tightenedGroups returns a synthetic, admin-tightened definition set (the v11
// "站长自行按分类收紧" state, not the all-open seed):
//
//   - group 1 (guest):      play on free types 1,2
//   - group 2 (default):    play on free types 1,2 and member type 50
//   - group 3 (VIP):        play on paid type 100 only
//
// Type 100 is the "付费分类" the acceptance assertions exercise.
func tightenedGroups() *MemoryDefinitions {
	d := NewMemoryDefinitions()
	d.Set(Group{
		ID:     vip.GuestGroupID,
		Status: 1,
		Rules:  []Key{TypeKey(1), TypeKey(2)},
		Popedom: map[Key]map[int]bool{
			TypeKey(1): playOnly(),
			TypeKey(2): playOnly(),
		},
	})
	d.Set(Group{
		ID:     vip.DefaultGroupID,
		Status: 1,
		Rules:  []Key{TypeKey(1), TypeKey(2), TypeKey(50)},
		Popedom: map[Key]map[int]bool{
			TypeKey(1):  playOnly(),
			TypeKey(2):  playOnly(),
			TypeKey(50): playOnly(),
		},
	})
	d.Set(Group{
		ID:     3,
		Status: 1,
		Rules:  []Key{TypeKey(100)},
		Popedom: map[Key]map[int]bool{
			TypeKey(100): playOnly(),
		},
	})
	return d
}

func TestActionColumn(t *testing.T) {
	cases := []struct {
		action string
		want   int
		ok     bool
	}{
		{ActionList, 1, true},
		{ActionDetail, 2, true},
		{ActionPlay, 3, true},
		{ActionDown, 4, true},
		{ActionTrysee, 5, true},
		{"unknown", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := actionColumn(c.action)
		if got != c.want || ok != c.ok {
			t.Errorf("actionColumn(%q) = (%d, %v), want (%d, %v)", c.action, got, ok, c.want, c.ok)
		}
	}
}

func TestAllowsUnknownAction(t *testing.T) {
	_, err := Allows([]uint16{vip.GuestGroupID}, map[uint16]Group{}, 1, "bogus")
	if !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("Allows(unknown) err = %v, want ErrUnknownAction", err)
	}
}

func TestAllowsDecisionMatrix(t *testing.T) {
	// defs keyed by id; each case describes the effective ids and expected
	// verdict for a given (type, action).
	full := Group{
		ID:      10,
		Status:  1,
		Rules:   []Key{WildcardKey},
		Popedom: map[Key]map[int]bool{WildcardKey: allColumns()},
	}
	playType5 := Group{
		ID:      11,
		Status:  1,
		Rules:   []Key{TypeKey(5)},
		Popedom: map[Key]map[int]bool{TypeKey(5): playOnly()},
	}
	disabled := Group{
		ID:      12,
		Status:  0, // disabled: must never allow, even though rules/popedom grant
		Rules:   []Key{WildcardKey},
		Popedom: map[Key]map[int]bool{WildcardKey: allColumns()},
	}
	emptySpecific := Group{
		// Wildcard grants play, but type 5 has an explicit (empty) grant — the
		// concrete key must take precedence and NOT fall back to the wildcard.
		ID:     13,
		Status: 1,
		Rules:  []Key{WildcardKey},
		Popedom: map[Key]map[int]bool{
			WildcardKey: playOnly(),
			TypeKey(5):  {},
		},
	}
	defs := map[uint16]Group{
		full.ID:          full,
		playType5.ID:     playType5,
		disabled.ID:      disabled,
		emptySpecific.ID: emptySpecific,
	}

	cases := []struct {
		name         string
		effectiveIDs []uint16
		typeID       int
		action       string
		want         bool
	}{
		{"wildcard rule allows any type", []uint16{10}, 999, ActionList, true},
		{"wildcard rule allows play", []uint16{10}, 999, ActionPlay, true},
		{"specific type rule matches", []uint16{11}, 5, ActionPlay, true},
		{"specific type rule does not match other type", []uint16{11}, 6, ActionPlay, false},
		{"play grant denies down", []uint16{11}, 5, ActionDown, false},
		{"disabled group never allows", []uint16{12}, 999, ActionPlay, false},
		{"empty specific popedom does not fall back to wildcard", []uint16{13}, 5, ActionPlay, false},
		{"empty specific popedom still allows other type via wildcard", []uint16{13}, 6, ActionPlay, true},
		{"missing definition is skipped (fail-closed)", []uint16{99}, 1, ActionPlay, false},
		{"empty effective set denies", nil, 1, ActionPlay, false},
		{"union: any effective group allows", []uint16{11, 12}, 5, ActionPlay, true},
		{"union: none allows", []uint16{11, 13}, 5, ActionDown, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Allows(c.effectiveIDs, defs, c.typeID, c.action)
			if err != nil {
				t.Fatalf("Allows err = %v", err)
			}
			if got != c.want {
				t.Fatalf("Allows(%v, %d, %q) = %v, want %v", c.effectiveIDs, c.typeID, c.action, got, c.want)
			}
		})
	}
}

func TestServiceGuestPaidCategoryDenied(t *testing.T) {
	// Acceptance 1: 游客访问付费分类被拒。A guest is always group 1; group 1
	// does not cover the paid type 100, so the gate must deny — while the same
	// guest still reads the free types 1,2.
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	store := groups.NewMemoryStore() // guest: no mappings at all
	svc := New(tightenedGroups(), groups.New(store))

	got, err := svc.IsAllowed(ctx, 0, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(guest, paid) err = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(guest, 100, play) = true, want false (paid category denied)")
	}

	// Sanity: the same guest can read the free category 1 (group 1 grants play).
	got, err = svc.IsAllowed(ctx, 0, 1, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(guest, free) err = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(guest, 1, play) = false, want true (free category open)")
	}
}

func TestServiceVIPExpiryNextRequest(t *testing.T) {
	// Acceptance 2: 付费会员 VIP 过期后下一请求即被拒。The same user, same
	// (type, action), only vip_end_at changes between the two requests: the
	// first is allowed while the paid group is effective; the next is denied
	// once vip_end_at has reached now (exclusive boundary).
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	defs := tightenedGroups()
	store := groups.NewMemoryStore()
	store.SetMapping(7, []uint16{vip.DefaultGroupID, 3}) // default + paid VIP
	store.SetVipEndAt(7, ts("2026-12-15 12:00:01"))      // future → active

	svc := New(defs, groups.New(store))

	// First request: VIP active, effective groups [2,3]; group 3 allows 100.
	got, err := svc.IsAllowed(ctx, 7, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(active vip) err = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(active vip, 100, play) = false, want true")
	}

	// The VIP expires: vip_end_at now equals now (v11 `> date(...)` is false).
	store.SetVipEndAt(7, now)

	// Next request: effective groups fall back to [2]; group 2 does not cover
	// the paid type 100 → denied.
	got, err = svc.IsAllowed(ctx, 7, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(expired vip) err = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(expired vip, 100, play) = true, want false (expired VIP denied)")
	}

	// The free type the user still holds via group 2 remains readable.
	got, err = svc.IsAllowed(ctx, 7, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(expired vip, free) err = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(expired vip, 50, play) = false, want true (free group still readable)")
	}
}

func TestServiceFreeGroupAlwaysReadable(t *testing.T) {
	// Acceptance 3: 免费组恒可读。A default member (group 2 only) with no
	// vip_end_at at all can still read the member type 50 — free groups are
	// effective regardless of vip_end_at (nil included).
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	store := groups.NewMemoryStore()
	store.SetMapping(8, []uint16{vip.DefaultGroupID}) // free-only, no vip set
	svc := New(tightenedGroups(), groups.New(store))

	got, err := svc.IsAllowed(ctx, 8, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(free member) err = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(free member, 50, play) = false, want true (free group readable)")
	}

	// The free member is still denied the paid category (not covered by group 2).
	got, err = svc.IsAllowed(ctx, 8, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(free member, paid) err = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(free member, 100, play) = true, want false")
	}
}

func TestServiceNoMappingFallsBackToGroup2(t *testing.T) {
	// 无映射回落组 2: a signed-in user with no user_group_map row is group 2,
	// not group 1, and gets the default member's grants.
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	svc := New(tightenedGroups(), groups.New(groups.NewMemoryStore()))

	got, err := svc.IsAllowed(ctx, 42, 50, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(no-mapping) err = %v", err)
	}
	if !got {
		t.Fatalf("IsAllowed(no-mapping, 50, play) = false, want true (group 2 fallback)")
	}

	// But the fallback group 2 does not open the paid category 100.
	got, err = svc.IsAllowed(ctx, 42, 100, ActionPlay, now)
	if err != nil {
		t.Fatalf("IsAllowed(no-mapping, paid) err = %v", err)
	}
	if got {
		t.Fatalf("IsAllowed(no-mapping, 100, play) = true, want false")
	}
}

func TestServiceIsAllowedFourArgContract(t *testing.T) {
	// domains/08-member.md §F contract signature omits the clock; the variadic
	// form accepts both four-argument callers (wall clock) and explicit-now ones.
	ctx := context.Background()
	store := groups.NewMemoryStore()
	store.SetMapping(9, []uint16{vip.DefaultGroupID, 3})
	store.SetVipEndAt(9, ts("2099-01-01 00:00:00"))
	svc := New(tightenedGroups(), groups.New(store))

	got, err := svc.IsAllowed(ctx, 9, 100, ActionPlay)
	if err != nil {
		t.Fatalf("IsAllowed(4-arg, active vip) err = %v", err)
	}
	if !got {
		t.Fatal("IsAllowed(4-arg, active vip, 100, play) = false, want true")
	}

	store.SetVipEndAt(9, ts("2000-01-01 00:00:00"))
	got, err = svc.IsAllowed(ctx, 9, 100, ActionPlay)
	if err != nil {
		t.Fatalf("IsAllowed(4-arg, expired vip) err = %v", err)
	}
	if got {
		t.Fatal("IsAllowed(4-arg, expired vip, 100, play) = true, want false")
	}
}

func TestServiceUnknownActionSkipsSources(t *testing.T) {
	// v11 throws InvalidArgumentException before any DB/cache read. The slice
	// must validate the action before touching either source — prove it with
	// providers that would error if called.
	svc := New(
		DefinitionsFunc(func(context.Context, []uint16) (map[uint16]Group, error) {
			t.Fatal("definitions source must not be called for an unknown action")
			return nil, nil
		}),
		EffectiveGroupProviderFunc(func(context.Context, uint32, time.Time) ([]uint16, error) {
			t.Fatal("effective-group source must not be called for an unknown action")
			return nil, nil
		}),
	)

	_, err := svc.IsAllowed(context.Background(), 1, 1, "bogus", ts("2026-12-15 12:00:00"))
	if !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("IsAllowed(unknown) err = %v, want ErrUnknownAction", err)
	}
}

// DefinitionsFunc adapts a function to Definitions.
type DefinitionsFunc func(ctx context.Context, ids []uint16) (map[uint16]Group, error)

func (f DefinitionsFunc) Get(ctx context.Context, ids []uint16) (map[uint16]Group, error) {
	return f(ctx, ids)
}

func TestServiceErrorPropagation(t *testing.T) {
	ctx := context.Background()
	now := ts("2026-12-15 12:00:00")

	t.Run("effective group error propagates", func(t *testing.T) {
		svc := New(tightenedGroups(), EffectiveGroupProviderFunc(
			func(context.Context, uint32, time.Time) ([]uint16, error) {
				return nil, context.DeadlineExceeded
			},
		))
		if _, err := svc.IsAllowed(ctx, 7, 1, ActionPlay, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("IsAllowed err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("definitions error propagates", func(t *testing.T) {
		svc := New(
			DefinitionsFunc(func(context.Context, []uint16) (map[uint16]Group, error) {
				return nil, context.DeadlineExceeded
			}),
			EffectiveGroupProviderFunc(
				func(context.Context, uint32, time.Time) ([]uint16, error) {
					return []uint16{vip.GuestGroupID}, nil
				},
			),
		)
		if _, err := svc.IsAllowed(ctx, 7, 1, ActionPlay, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("IsAllowed err = %v, want context.DeadlineExceeded", err)
		}
	})
}
