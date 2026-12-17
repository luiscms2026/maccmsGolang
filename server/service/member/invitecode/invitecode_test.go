package invitecode

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

var fixedTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// seqGen returns a CodeGenerator that yields the given codes in order and then
// keeps repeating the last one. It lets tests drive collision/retry paths
// deterministically (the real 31^8 space never collides).
func seqGen(codes ...string) CodeGenerator {
	i := 0
	return func() string {
		if i < len(codes) {
			c := codes[i]
			i++
			return c
		}
		return codes[len(codes)-1]
	}
}

func TestGenerateCodeIdempotentExistingCode(t *testing.T) {
	store := NewMemoryStore(Member{ID: 1, InviteCode: "EXISTING"})
	svc := New(store, Deps{Codegen: seqGen("SHOULDNOT")})

	got, err := svc.GenerateCode(ctx(), User{ID: 1, InviteCode: "EXISTING"})
	if err != nil {
		t.Fatalf("GenerateCode() err = %v", err)
	}
	if got != "EXISTING" {
		t.Fatalf("GenerateCode() = %q, want %q", got, "EXISTING")
	}
	// The existing code must be returned without consulting the generator or
	// the store: the member still has exactly its original code.
	if store.Code(1) != "EXISTING" {
		t.Fatalf("stored code = %q, want %q", store.Code(1), "EXISTING")
	}
}

func TestGenerateCodeAssignsWhenEmpty(t *testing.T) {
	store := NewMemoryStore(Member{ID: 1, InviteCode: ""})
	svc := New(store, Deps{Codegen: seqGen("ABCDEFGH")})

	got, err := svc.GenerateCode(ctx(), User{ID: 1})
	if err != nil {
		t.Fatalf("GenerateCode() err = %v", err)
	}
	if got != "ABCDEFGH" {
		t.Fatalf("GenerateCode() = %q, want %q", got, "ABCDEFGH")
	}
	if store.Code(1) != "ABCDEFGH" {
		t.Fatalf("stored code = %q, want %q", store.Code(1), "ABCDEFGH")
	}
}

func TestAssignCodeSkipsTakenCandidate(t *testing.T) {
	// Member 2 already holds TAKEN11; the first candidate collides, the second
	// is free. The retry loop must skip the taken one and land on the free one.
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: ""},
		Member{ID: 2, InviteCode: "TAKEN11"},
	)
	svc := New(store, Deps{Codegen: seqGen("TAKEN11", "FREE0001")})

	got, err := svc.AssignCode(ctx(), 1)
	if err != nil {
		t.Fatalf("AssignCode() err = %v", err)
	}
	if got != "FREE0001" {
		t.Fatalf("AssignCode() = %q, want %q", got, "FREE0001")
	}
	if store.Code(1) != "FREE0001" {
		t.Fatalf("stored code = %q, want %q", store.Code(1), "FREE0001")
	}
}

func TestAssignCodeReturnsConcurrentExistingCode(t *testing.T) {
	// affected===0 path: the conditional update fails because the code is
	// already set (as if a concurrent request wrote it), so the loop reads the
	// stored code back and returns it — idempotent, no error.
	store := NewMemoryStore(Member{ID: 1, InviteCode: "CONCUR01"})
	svc := New(store, Deps{Codegen: seqGen("NEWCODE1")})

	got, err := svc.AssignCode(ctx(), 1)
	if err != nil {
		t.Fatalf("AssignCode() err = %v", err)
	}
	if got != "CONCUR01" {
		t.Fatalf("AssignCode() = %q, want %q", got, "CONCUR01")
	}
}

func TestAssignCodeRetriesExhausted(t *testing.T) {
	// Every candidate is already taken by member 2, and member 1 stays empty,
	// so the loop exhausts maxAttempts and returns the runtime sentinel.
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: ""},
		Member{ID: 2, InviteCode: "TAKEN11"},
	)
	svc := New(store, Deps{Codegen: seqGen("TAKEN11")})

	if _, err := svc.AssignCode(ctx(), 1); !errors.Is(err, ErrRetriesExhausted) {
		t.Fatalf("AssignCode() err = %v, want ErrRetriesExhausted", err)
	}
}

func TestListInviteesOnlyThreeFields(t *testing.T) {
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: "MINE1234", NickName: "我"},
		Member{ID: 2, NickName: "Alice", CreatedAt: fixedTime, PID: 1},
	)
	svc := New(store, Deps{})

	page, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: 1})
	if err != nil {
		t.Fatalf("ListInvitees() err = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(page.Items))
	}
	item := page.Items[0]
	if item.ID != 2 || item.NickName != "Alice" {
		t.Fatalf("item = %+v, want id=2 nick_name=Alice", item)
	}

	// The DTO must serialize to exactly the three public keys — never name /
	// email / phone. This is the v11 `not->toHaveKey('name')` security gate.
	b, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("json.Marshal err = %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatalf("json.Unmarshal err = %v", err)
	}
	if len(keys) != 3 {
		t.Fatalf("serialized invitee has %d keys %v, want exactly 3", len(keys), keys)
	}
	for _, want := range []string{"id", "nick_name", "created_at"} {
		if _, ok := keys[want]; !ok {
			t.Fatalf("serialized invitee missing key %q (have %v)", want, keys)
		}
	}
}

func TestListInviteesLevelFiltering(t *testing.T) {
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: "MINE1234"},
		Member{ID: 2, PID: 1, CreatedAt: fixedTime},          // level 1
		Member{ID: 3, PID: 1, PID2: 0, CreatedAt: fixedTime}, // level 1
		Member{ID: 4, PID2: 1, CreatedAt: fixedTime},         // level 2
		Member{ID: 5, PID3: 1, CreatedAt: fixedTime},         // level 3
		Member{ID: 6, PID: 99, CreatedAt: fixedTime},         // unrelated
	)
	svc := New(store, Deps{})

	cases := []struct {
		level int
		want  int64
	}{
		{level: 1, want: 2},
		{level: 2, want: 1},
		{level: 3, want: 1},
	}
	for _, tc := range cases {
		page, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: tc.level})
		if err != nil {
			t.Fatalf("ListInvitees(level=%d) err = %v", tc.level, err)
		}
		if page.Total != tc.want {
			t.Fatalf("ListInvitees(level=%d).Total = %d, want %d", tc.level, page.Total, tc.want)
		}
		if int64(len(page.Items)) != tc.want {
			t.Fatalf("ListInvitees(level=%d) items = %d, want %d", tc.level, len(page.Items), tc.want)
		}
	}
}

func TestListInviteesOrderingAndPagination(t *testing.T) {
	base := fixedTime
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: "MINE1234"},
		Member{ID: 2, NickName: "oldest", CreatedAt: base, PID: 1},
		Member{ID: 3, NickName: "newest", CreatedAt: base.Add(2 * time.Hour), PID: 1},
		Member{ID: 4, NickName: "middle", CreatedAt: base.Add(time.Hour), PID: 1},
	)
	svc := New(store, Deps{})

	// Order: created_at desc → id=3 (newest), id=4 (middle), id=2 (oldest).
	page, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: 1, Page: 1, PerPage: 2})
	if err != nil {
		t.Fatalf("ListInvitees() err = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("Total = %d, want 3", page.Total)
	}
	if page.PerPage != 2 {
		t.Fatalf("PerPage = %d, want 2", page.PerPage)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(page.Items))
	}
	if page.Items[0].ID != 3 || page.Items[1].ID != 4 {
		t.Fatalf("page 1 order = [%d %d], want [3 4]", page.Items[0].ID, page.Items[1].ID)
	}

	page2, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: 1, Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("ListInvitees(page 2) err = %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].ID != 2 {
		t.Fatalf("page 2 items = %+v, want single id=2", page2.Items)
	}
}

func TestListInviteesValidation(t *testing.T) {
	svc := New(NewMemoryStore(Member{ID: 1, InviteCode: "MINE1234"}), Deps{})

	for _, level := range []int{0, 4, -1, 99} {
		if _, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: level}); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("ListInvitees(level=%d) err = %v, want ErrValidationFailed", level, err)
		}
		if Code(ErrValidationFailed) != CodeValidationFailed {
			t.Fatalf("Code(ErrValidationFailed) = %q, want %q", Code(ErrValidationFailed), CodeValidationFailed)
		}
	}
}

func TestSummaryAggregation(t *testing.T) {
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: "MINE1234"},
		Member{ID: 2, PID: 1},  // level 1
		Member{ID: 3, PID: 1},  // level 1
		Member{ID: 4, PID2: 1}, // level 2
	)
	svc := New(store, Deps{
		Config: func() MilestoneConfig {
			return MilestoneConfig{
				Status: true,
				Tiers:  `[{"count":5,"group_id":0,"duration":"","points":100},{"count":10,"group_id":0,"duration":"","points":200}]`,
			}
		},
		Points: func(_ context.Context, _ uint32, biz string) (int64, error) {
			return map[string]int64{"invite_register": 100, "invite_visit": 50}[biz], nil
		},
	})

	got, err := svc.Summary(ctx(), User{ID: 1, InviteCode: "MINE1234", InviteCount: 7, InviteRewardLevel: 5})
	if err != nil {
		t.Fatalf("Summary() err = %v", err)
	}

	if got.InviteCode != "MINE1234" {
		t.Fatalf("InviteCode = %q, want MINE1234", got.InviteCode)
	}
	if got.Invitees != (InviteeCounts{Level1: 2, Level2: 1, Level3: 0}) {
		t.Fatalf("Invitees = %+v, want {2 1 0}", got.Invitees)
	}

	m := got.Milestone
	if !m.Status || m.InviteCount != 7 || m.RewardLevel != 5 {
		t.Fatalf("Milestone = %+v, want status=true count=7 level=5", m)
	}
	// First tier with count > reward_level(5) is 10; remaining = 10-7 = 3.
	if m.NextTier == nil || m.NextTier.Count != 10 || m.NextTier.Remaining != 3 {
		t.Fatalf("NextTier = %+v, want {count:10 remaining:3}", m.NextTier)
	}

	if got.PointsTotals["invite_register"] != 100 || got.PointsTotals["invite_visit"] != 50 {
		t.Fatalf("PointsTotals = %+v, want invite_register=100 invite_visit=50", got.PointsTotals)
	}
	if got.PointsTotals["invite_milestone"] != 0 || got.PointsTotals["invite_commission"] != 0 {
		t.Fatalf("PointsTotals = %+v, want unconfigured biz types 0", got.PointsTotals)
	}
}

func TestSummaryNextTierNilWhenExhausted(t *testing.T) {
	svc := New(NewMemoryStore(Member{ID: 1, InviteCode: "MINE1234"}), Deps{
		Config: func() MilestoneConfig {
			return MilestoneConfig{
				Status: true,
				Tiers:  `[{"count":5,"group_id":0,"duration":"","points":100}]`,
			}
		},
	})

	got, err := svc.Summary(ctx(), User{ID: 1, InviteCode: "MINE1234", InviteCount: 10, InviteRewardLevel: 5})
	if err != nil {
		t.Fatalf("Summary() err = %v", err)
	}
	if got.Milestone.NextTier != nil {
		t.Fatalf("NextTier = %+v, want nil (all tiers reached)", got.Milestone.NextTier)
	}
}

func TestStoreFailurePropagates(t *testing.T) {
	sentinel := errors.New("synthetic db down")
	store := NewMemoryStore(Member{ID: 1, InviteCode: ""})
	svc := New(store, Deps{})
	store.Fail(sentinel)

	if _, err := svc.GenerateCode(ctx(), User{ID: 1}); !errors.Is(err, sentinel) {
		t.Fatalf("GenerateCode() err = %v, want sentinel", err)
	}
	if _, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: 1}); !errors.Is(err, sentinel) {
		t.Fatalf("ListInvitees() err = %v, want sentinel", err)
	}
	if _, err := svc.Summary(ctx(), User{ID: 1}); !errors.Is(err, sentinel) {
		t.Fatalf("Summary() err = %v, want sentinel", err)
	}
	if Code(sentinel) != "" {
		t.Fatalf("Code(store error) = %q, want \"\"", Code(sentinel))
	}
}

func TestNilStoreFailsClosed(t *testing.T) {
	svc := New(nil, Deps{})

	if _, err := svc.GenerateCode(ctx(), User{ID: 1}); !errors.Is(err, errNotConfigured) {
		t.Fatalf("GenerateCode(nil store) err = %v, want errNotConfigured", err)
	}
	if _, err := svc.Summary(ctx(), User{ID: 1}); !errors.Is(err, errNotConfigured) {
		t.Fatalf("Summary(nil store) err = %v, want errNotConfigured", err)
	}
}

func TestDefaultCodeGeneratorShape(t *testing.T) {
	gen := DefaultCodeGenerator()
	for i := 0; i < 200; i++ {
		code := gen()
		if len(code) != inviteCodeLength {
			t.Fatalf("code %q length = %d, want %d", code, len(code), inviteCodeLength)
		}
		for _, c := range code {
			ok := false
			for _, a := range inviteAlphabet {
				if c == a {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("code %q contains %q outside alphabet %q", code, c, inviteAlphabet)
			}
		}
	}
}
