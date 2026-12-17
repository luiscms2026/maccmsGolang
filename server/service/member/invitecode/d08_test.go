package invitecode

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestD08 is the D08 domain acceptance entry for the invite-code slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the 08-member.md §G.4 「邀请并发幂等」 assertion — two concurrent
// generateCode calls converge on the same unique code via the affected===1
// conditional update, never two different codes — plus the §A.6 downline field
// restriction (only id/nick_name/created_at). The third acceptance gate of this
// card ("resolveInviter silently ignores status!==1") is owned by the sibling
// member/invite package (invite.go ResolveInviter / ResolveInviterByID) and is
// deliberately not re-implemented here; it is covered by that package's
// TestResolveInviter (banned/pending inviter → nil).
func TestD08(t *testing.T) {
	t.Run("G04/concurrent_generate_code_same_unique_code", testD08ConcurrentGenerateCode)
	t.Run("A6/downline_list_only_three_public_fields", testD08DownlineOnlyThreeFields)
}

// testD08ConcurrentGenerateCode is the §G.4 assertion: N concurrent
// generateCode calls for the same member all return the same code and the
// member ends with exactly that one code — the affected===1 conditional update
// plus the read-back-on-affected-0 path make the assignment idempotent without
// a unique index. Each goroutine draws a distinct candidate (atomic counter),
// so the loser of the write race must read the winner's code back rather than
// write a second code.
func testD08ConcurrentGenerateCode(t *testing.T) {
	store := NewMemoryStore(Member{ID: 1, InviteCode: ""})

	var next atomic.Uint64
	gen := func() string {
		return fmt.Sprintf("%08X", next.Add(1))
	}
	svc := New(store, Deps{Codegen: gen})

	const n = 16
	codes := make([]string, n)
	errs := make([]error, n)

	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], errs[i] = svc.GenerateCode(ctx(), User{ID: 1})
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d GenerateCode() err = %v", i, errs[i])
		}
		if codes[i] == "" {
			t.Fatalf("goroutine %d returned empty code", i)
		}
		if codes[i] != codes[0] {
			t.Fatalf("concurrent codes diverge: [0]=%q [%d]=%q, want all equal", codes[0], i, codes[i])
		}
	}

	if got := store.Code(1); got != codes[0] {
		t.Fatalf("stored code = %q, want %q (exactly one unique code)", got, codes[0])
	}
}

// testD08DownlineOnlyThreeFields is the §A.6 assertion: the downline list at
// every level returns rows projected onto id/nick_name/created_at, so no login
// name or contact can leak — verified structurally through the serialized JSON
// key set, not just by reading fields.
func testD08DownlineOnlyThreeFields(t *testing.T) {
	store := NewMemoryStore(
		Member{ID: 1, InviteCode: "MINE1234"},
		Member{ID: 2, NickName: "甲", CreatedAt: fixedTime, PID: 1},
		Member{ID: 3, NickName: "乙", CreatedAt: fixedTime.Add(time.Hour), PID: 1},
	)
	svc := New(store, Deps{})

	page, err := svc.ListInvitees(ctx(), 1, ListQuery{Level: 1})
	if err != nil {
		t.Fatalf("ListInvitees() err = %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(page.Items))
	}

	for _, item := range page.Items {
		assertInviteeThreeFields(t, item)
	}
}

// assertInviteeThreeFields asserts that an Invitee serializes to exactly the
// three public JSON keys (id / nick_name / created_at) — the v11
// `not->toHaveKey('name')` security gate, enforced structurally.
func assertInviteeThreeFields(t *testing.T, item Invitee) {
	t.Helper()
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
