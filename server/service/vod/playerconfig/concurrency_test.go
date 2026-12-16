package playerconfig

import (
	"context"
	"sync"
	"testing"
)

// TestConcurrentCreateUniqueCode exercises the uk_code unique-key fallback: two
// concurrent Create calls for the same code both pass the pre-check, and the
// store's unique constraint (ErrCodeConflict) maps exactly one of them to
// player_code_duplicate — never two rows, never a 500. This is the in-memory
// analogue of v11 insertRow() catching the MySQL 1062 DuplicateException.
func TestConcurrentCreateUniqueCode(t *testing.T) {
	ctx := context.Background()
	svc, store := newService()

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = svc.Create(ctx, KindPlayer, map[string]any{"code": "dplayer"})
		}(i)
	}
	wg.Wait()

	okCount := 0
	dupCount := 0
	for _, err := range errs {
		switch {
		case err == nil:
			okCount++
		case Code(err) == CodePlayerCodeDuplicate:
			dupCount++
		default:
			t.Fatalf("unexpected err = %v", err)
		}
	}
	if okCount != 1 {
		t.Fatalf("successful creates = %d, want 1", okCount)
	}
	if dupCount != n-1 {
		t.Fatalf("duplicate creates = %d, want %d", dupCount, n-1)
	}
	if rows := store.Snapshot(KindPlayer); len(rows) != 1 {
		t.Fatalf("rows after concurrent create = %d, want 1", len(rows))
	}
}
