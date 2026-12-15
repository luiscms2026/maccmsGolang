package mpt

import (
	"context"
	"errors"
	"testing"
)

func TestSelectRule(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		_, ok := SelectRule(nil)
		if ok {
			t.Fatal("SelectRule(nil) reported a winner")
		}
	})

	t.Run("single", func(t *testing.T) {
		got, ok := SelectRule([]Rule{{ID: 7, Points: 40}})
		if !ok || got.ID != 7 {
			t.Fatalf("got (%v, %v), want (id=7, true)", got, ok)
		}
	})

	t.Run("lowest_points_wins", func(t *testing.T) {
		candidates := []Rule{
			{ID: 1, Points: 80},
			{ID: 2, Points: 30},
			{ID: 3, Points: 50},
		}
		got, ok := SelectRule(candidates)
		if !ok || got.ID != 2 {
			t.Fatalf("got id=%d, want 2 (30 points is lowest)", got.ID)
		}
	})

	t.Run("points_tie_smallest_id_wins", func(t *testing.T) {
		candidates := []Rule{
			{ID: 5, Points: 50},
			{ID: 3, Points: 50},
			{ID: 9, Points: 50},
		}
		got, ok := SelectRule(candidates)
		if !ok || got.ID != 3 {
			t.Fatalf("got id=%d, want 3 (smallest id on tie)", got.ID)
		}
	})
}

func TestIdempotencyKeyAndScopeTypes(t *testing.T) {
	if got := IdempotencyKey(ScopeType, 42); got != "mpt_scope:type:42" {
		t.Fatalf("IdempotencyKey(type,42) = %q", got)
	}
	if got := IdempotencyKey(ScopeTopic, 7); got != "mpt_scope:topic:7" {
		t.Fatalf("IdempotencyKey(topic,7) = %q", got)
	}
	if !IsScopeType(ScopeType) || !IsScopeType(ScopeTopic) || IsScopeType("bogus") {
		t.Fatal("IsScopeType returned wrong result")
	}
	if len(ScopeTypes()) != 2 {
		t.Fatal("ScopeTypes should return exactly two values")
	}
}

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrNotEnabled, CodeNotEnabled},
		{ErrRuleNotFound, CodeRuleNotFound},
		{ErrRuleDisabled, CodeRuleDisabled},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestFindApplicableRule(t *testing.T) {
	ctx := context.Background()

	t.Run("plugin_disabled_yields_nil", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(false)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleEnabled})

		svc := New(repo)
		rule, err := svc.FindApplicableRule(ctx, 10, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil) when plugin disabled", rule, err)
		}
	})

	t.Run("no_matching_rule_yields_nil", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)

		svc := New(repo)
		rule, err := svc.FindApplicableRule(ctx, 10, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", rule, err)
		}
	})

	t.Run("type_rule_only", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 1 {
			t.Fatalf("got (%v, %v), want rule id=1", rule, err)
		}
	})

	t.Run("topic_rule_only", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddTopicRelation(100, 55)
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeTopic, ScopeID: 55, Points: 60, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 2 {
			t.Fatalf("got (%v, %v), want topic rule id=2", rule, err)
		}
	})

	t.Run("conflict_priority_lowest_points", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		// type rule 80 points, topic rule 30 points → topic wins.
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 80, Status: RuleEnabled})
		repo.AddTopicRelation(100, 55)
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeTopic, ScopeID: 55, Points: 30, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 2 {
			t.Fatalf("got (%v, %v), want topic rule id=2 (lower points)", rule, err)
		}
	})

	t.Run("conflict_priority_tie_smallest_id", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		// Both 50 points; the type rule id=1 < topic rule id=2 → type wins.
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 50, Status: RuleEnabled})
		repo.AddTopicRelation(100, 55)
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeTopic, ScopeID: 55, Points: 50, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 1 {
			t.Fatalf("got (%v, %v), want type rule id=1 (smallest id on tie)", rule, err)
		}
	})

	t.Run("multiple_topics_lowest_points_wins", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		// A vod of type 10 belongs to two topics (55, 66): the type rule is
		// 80 points, topic 55 is 50 points and topic 66 is 30 points. The
		// winner must be the lowest across type + every topic (v11
		// "可能不止一个专题" — the candidate set is not just type + one topic).
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 80, Status: RuleEnabled})
		repo.AddTopicRelation(100, 55)
		repo.AddTopicRelation(100, 66)
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeTopic, ScopeID: 55, Points: 50, Status: RuleEnabled})
		repo.AddRule(Rule{ID: 3, ScopeType: ScopeTopic, ScopeID: 66, Points: 30, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 3 {
			t.Fatalf("got (%v, %v), want topic rule id=3 (30 points, lowest of three candidates)", rule, err)
		}
	})

	t.Run("multiple_topics_tie_smallest_id_wins", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		// Two topics tie at 40 points; the smaller rule id (3 < 5) must win,
		// and both beat the 90-point type rule.
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 90, Status: RuleEnabled})
		repo.AddTopicRelation(100, 55)
		repo.AddTopicRelation(100, 66)
		repo.AddRule(Rule{ID: 5, ScopeType: ScopeTopic, ScopeID: 55, Points: 40, Status: RuleEnabled})
		repo.AddRule(Rule{ID: 3, ScopeType: ScopeTopic, ScopeID: 66, Points: 40, Status: RuleEnabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 3 {
			t.Fatalf("got (%v, %v), want topic rule id=3 (smallest id on points tie)", rule, err)
		}
	})

	t.Run("disabled_rule_is_not_selected", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		// Only a disabled type rule matches → no applicable rule.
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleDisabled})

		rule, err := New(repo).FindApplicableRule(ctx, 10, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil) for disabled-only rule", rule, err)
		}
	})
}

func TestIsVodUnlocked(t *testing.T) {
	ctx := context.Background()

	newRepo := func() *MemoryRepo {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleEnabled})
		return repo
	}

	t.Run("no_rule_is_passable", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		ok, err := New(repo).IsVodUnlocked(ctx, 1, 10, 100)
		if err != nil || !ok {
			t.Fatalf("got (%v, %v), want (true, nil)", ok, err)
		}
	})

	t.Run("guest_is_blocked", func(t *testing.T) {
		ok, err := New(newRepo()).IsVodUnlocked(ctx, 0, 10, 100)
		if err != nil || ok {
			t.Fatalf("got (%v, %v), want (false, nil) for guest", ok, err)
		}
	})

	t.Run("unlocked_user_passes", func(t *testing.T) {
		repo := newRepo()
		repo.AddUnlock(Unlock{UserID: 9, ScopeType: ScopeType, ScopeID: 10})
		ok, err := New(repo).IsVodUnlocked(ctx, 9, 10, 100)
		if err != nil || !ok {
			t.Fatalf("got (%v, %v), want (true, nil)", ok, err)
		}
	})

	t.Run("not_unlocked_user_blocked", func(t *testing.T) {
		ok, err := New(newRepo()).IsVodUnlocked(ctx, 9, 10, 100)
		if err != nil || ok {
			t.Fatalf("got (%v, %v), want (false, nil)", ok, err)
		}
	})
}

func TestUnlock(t *testing.T) {
	ctx := context.Background()

	newRepo := func() *MemoryRepo {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleEnabled})
		return repo
	}

	t.Run("plugin_disabled_rejected", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(false)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleEnabled})

		res, err := New(repo).Unlock(ctx, 9, 1)
		if !errors.Is(err, ErrNotEnabled) || res != (UnlockResult{}) {
			t.Fatalf("got (%v, %v), want ErrNotEnabled", res, err)
		}
	})

	t.Run("rule_not_found", func(t *testing.T) {
		_, err := New(newRepo()).Unlock(ctx, 9, 999)
		if !errors.Is(err, ErrRuleNotFound) {
			t.Fatalf("got %v, want ErrRuleNotFound", err)
		}
	})

	t.Run("rule_disabled_rejected", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 40, Status: RuleDisabled})

		_, err := New(repo).Unlock(ctx, 9, 1)
		if !errors.Is(err, ErrRuleDisabled) {
			t.Fatalf("got %v, want ErrRuleDisabled", err)
		}
	})

	t.Run("first_unlock_debits_once", func(t *testing.T) {
		repo := newRepo()
		res, err := New(repo).Unlock(ctx, 9, 1)
		if err != nil {
			t.Fatal(err)
		}
		if res != (UnlockResult{Unlocked: true, Points: 40, Already: false}) {
			t.Fatalf("got %+v, want unlocked points=40 already=false", res)
		}
		if repo.Debits() != 1 {
			t.Fatalf("debits = %d, want 1", repo.Debits())
		}
	})

	t.Run("repeat_unlock_is_idempotent", func(t *testing.T) {
		repo := newRepo()
		svc := New(repo)

		if _, err := svc.Unlock(ctx, 9, 1); err != nil {
			t.Fatal(err)
		}
		res, err := svc.Unlock(ctx, 9, 1)
		if err != nil {
			t.Fatal(err)
		}
		if res != (UnlockResult{Unlocked: true, Points: 0, Already: true}) {
			t.Fatalf("got %+v, want already=true points=0", res)
		}
		if repo.Debits() != 1 {
			t.Fatalf("debits = %d, want 1 (no double charge)", repo.Debits())
		}
	})

	t.Run("scope_anchoring_rule_recreated_not_recharged", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 50, Status: RuleEnabled})
		svc := New(repo)

		if _, err := svc.Unlock(ctx, 9, 1); err != nil {
			t.Fatal(err)
		}
		if repo.Debits() != 1 {
			t.Fatalf("debits = %d, want 1 after first unlock", repo.Debits())
		}

		// Delete rule A, recreate rule B for the same scope (new id).
		repo.DeleteRule(1)
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeType, ScopeID: 10, Points: 50, Status: RuleEnabled})
		rule, err := svc.FindApplicableRule(ctx, 10, 100)
		if err != nil || rule == nil || rule.ID != 2 {
			t.Fatalf("FindApplicableRule after recreate = (%v, %v), want rule id=2", rule, err)
		}

		// The scope is still unlocked (P1-1: anchored to scope, not rule id).
		unlocked, err := svc.IsUnlockedByScope(ctx, 9, ScopeType, 10)
		if err != nil || !unlocked {
			t.Fatalf("IsUnlockedByScope = (%v, %v), want (true, nil)", unlocked, err)
		}

		// Unlocking the recreated rule B must be already=true, no second debit.
		res, err := svc.Unlock(ctx, 9, 2)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Already {
			t.Fatalf("got already=false, want already=true for recreated same-scope rule")
		}
		if repo.Debits() != 1 {
			t.Fatalf("debits = %d, want 1 (recreated rule must not double charge)", repo.Debits())
		}
	})

	t.Run("different_scopes_charge_independently", func(t *testing.T) {
		repo := NewMemoryRepo()
		repo.SetEnabled(true)
		repo.AddRule(Rule{ID: 1, ScopeType: ScopeType, ScopeID: 10, Points: 50, Status: RuleEnabled})
		repo.AddRule(Rule{ID: 2, ScopeType: ScopeTopic, ScopeID: 55, Points: 30, Status: RuleEnabled})
		svc := New(repo)

		resA, err := svc.Unlock(ctx, 9, 1)
		if err != nil || resA.Already {
			t.Fatalf("unlock A = (%+v, %v), want already=false", resA, err)
		}
		resB, err := svc.Unlock(ctx, 9, 2)
		if err != nil || resB.Already {
			t.Fatalf("unlock B = (%+v, %v), want already=false (different scope)", resB, err)
		}
		if repo.Debits() != 2 {
			t.Fatalf("debits = %d, want 2 (independent scopes)", repo.Debits())
		}
	})

	t.Run("different_users_same_scope_charge_independently", func(t *testing.T) {
		repo := newRepo()
		svc := New(repo)

		resA, err := svc.Unlock(ctx, 9, 1)
		if err != nil || resA.Already || resA.Points != 40 {
			t.Fatalf("user 9 unlock = (%+v, %v), want fresh 40-point debit", resA, err)
		}
		resB, err := svc.Unlock(ctx, 10, 1)
		if err != nil || resB.Already || resB.Points != 40 {
			t.Fatalf("user 10 unlock = (%+v, %v), want fresh 40-point debit", resB, err)
		}
		if repo.Debits() != 2 {
			t.Fatalf("debits = %d, want 2 (each user pays for the same scope)", repo.Debits())
		}
		// Replaying one user's unlock must still be free for that user only.
		replay, err := svc.Unlock(ctx, 9, 1)
		if err != nil || !replay.Already || replay.Points != 0 {
			t.Fatalf("user 9 replay = (%+v, %v), want already=true points=0", replay, err)
		}
		if repo.Debits() != 2 {
			t.Fatalf("debits after replay = %d, want 2", repo.Debits())
		}
	})

	t.Run("unlock_error_propagates", func(t *testing.T) {
		repo := newRepo()
		want := errors.New("points_insufficient_balance")
		repo.SetUnlockErr(want)

		_, err := New(repo).Unlock(ctx, 9, 1)
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
		if repo.Debits() != 0 {
			t.Fatalf("debits = %d, want 0 on error", repo.Debits())
		}
	})

	t.Run("concurrent_duplicate_insert_no_double_debit", func(t *testing.T) {
		// Two concurrent requests can both pass the IsUnlocked pre-check in the
		// race window and both reach the atomic Unlock. The second insert then
		// hits the (user_id, scope_type, scope_id) unique index and is swallowed
		// without a second debit (v11 catch(DuplicateException) — the second
		// line of defence after the ledger idempotency key). The repository
		// emulates that swallow here, so the debit must stay at exactly one.
		repo := newRepo()
		key := IdempotencyKey(ScopeType, 10)
		if err := repo.Unlock(ctx, 9, 1, ScopeType, 10, 40, key); err != nil {
			t.Fatalf("first Unlock: %v", err)
		}
		if err := repo.Unlock(ctx, 9, 1, ScopeType, 10, 40, key); err != nil {
			t.Fatalf("second (duplicate) Unlock: %v", err)
		}
		if repo.Debits() != 1 {
			t.Fatalf("debits = %d, want 1 (duplicate scope insert must not double charge)", repo.Debits())
		}
	})
}
