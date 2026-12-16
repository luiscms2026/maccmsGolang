package sitecheck

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func intp(v int) *int { return &v }

func newService(now string) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store, Options{Now: func() string { return now }}), store
}

// --- Classify (v11 CollectCheckError::classify) ---

func TestClassifyFourKnownKinds(t *testing.T) {
	cases := []struct {
		err  error
		want CheckError
	}{
		{ErrBlocked, Blocked},
		{ErrNetwork, Network},
		{ErrTooLarge, TooLarge},
		{ErrParse, Parse},
	}
	for _, c := range cases {
		got, err := Classify(c.err)
		if err != nil {
			t.Fatalf("Classify(%v) err = %v, want nil", c.err, err)
		}
		if got != c.want {
			t.Errorf("Classify(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestClassifyWrappedKindStillClassifies(t *testing.T) {
	// An adapter may wrap the sentinel with context; errors.Is must still
	// resolve it (mirrors v11 NetworkException's three subtypes all mapping to
	// "network").
	wrapped := fmt.Errorf("probe failed: %w", ErrNetwork)
	got, err := Classify(wrapped)
	if err != nil {
		t.Fatalf("Classify(wrapped) err = %v, want nil", err)
	}
	if got != Network {
		t.Errorf("Classify(wrapped) = %q, want %q", got, Network)
	}
}

func TestClassifyUnknownKindRejected(t *testing.T) {
	if _, err := Classify(errors.New("raw upstream message with secrets")); err == nil {
		t.Fatalf("Classify(unknown) err = nil, want error")
	}
}

func TestFourWordsAreFixedLiterals(t *testing.T) {
	// Assert the written-down literal values, not values computed from the
	// names — the column content is the contract.
	cases := []struct {
		got  CheckError
		want string
	}{
		{Blocked, "blocked"},
		{Network, "network"},
		{TooLarge, "too_large"},
		{Parse, "parse"},
	}
	for _, c := range cases {
		if string(c.got) != c.want {
			t.Errorf("word = %q, want %q", c.got, c.want)
		}
		if !c.got.Valid() {
			t.Errorf("word %q should be Valid", c.got)
		}
	}
}

// --- RecordCheckResult (v11 ResourceSiteCheckService::recordCheckResult) ---

func TestRecordOkWritesMeasuredLatencyAndEmptyError(t *testing.T) {
	svc, store := newService("2026-12-16 10:00:00")
	ctx := context.Background()
	latency := 42

	checkedAt, err := svc.RecordCheckResult(ctx, "http://example.com/api", StatusOk, intp(latency), nil)
	if err != nil {
		t.Fatalf("RecordCheckResult err = %v, want nil", err)
	}
	if checkedAt != "2026-12-16 10:00:00" {
		t.Errorf("checkedAt = %q, want injected now", checkedAt)
	}

	row, err := store.FindByHash(ctx, Hash("http://example.com/api"))
	if err != nil {
		t.Fatalf("FindByHash err = %v, want nil", err)
	}
	if row.Status != StatusOk {
		t.Errorf("Status = %v, want Ok", row.Status)
	}
	if row.CheckLatencyMs == nil || *row.CheckLatencyMs != latency {
		t.Errorf("CheckLatencyMs = %v, want %d", row.CheckLatencyMs, latency)
	}
	if row.CheckError != "" {
		t.Errorf("CheckError = %q, want empty", row.CheckError)
	}
	if row.CheckedAt == nil || *row.CheckedAt != "2026-12-16 10:00:00" {
		t.Errorf("CheckedAt = %v, want injected now", row.CheckedAt)
	}
}

func TestRecordFailedWritesOneFixedWordAndNullLatency(t *testing.T) {
	svc, store := newService("2026-12-16 10:00:01")
	ctx := context.Background()

	_, err := svc.RecordCheckResult(ctx, "http://example.com/api", StatusFailed, intp(99), ptrParse())
	if err != nil {
		t.Fatalf("RecordCheckResult err = %v, want nil", err)
	}

	row, err := store.FindByHash(ctx, Hash("http://example.com/api"))
	if err != nil {
		t.Fatalf("FindByHash err = %v, want nil", err)
	}
	if row.Status != StatusFailed {
		t.Errorf("Status = %v, want Failed", row.Status)
	}
	if row.CheckLatencyMs != nil {
		t.Errorf("CheckLatencyMs = %v, want nil (failure latency is not a signal)", row.CheckLatencyMs)
	}
	if row.CheckError != "parse" {
		t.Errorf("CheckError = %q, want %q", row.CheckError, "parse")
	}
}

func TestRecordSameNormalizedURLDoesNotDuplicateRows(t *testing.T) {
	svc, store := newService("2026-12-16 10:00:02")
	ctx := context.Background()

	// First: success for the canonical spelling.
	if _, err := svc.RecordCheckResult(ctx, "HTTP://Example.com:80/api/", StatusOk, intp(12), nil); err != nil {
		t.Fatalf("first RecordCheckResult err = %v", err)
	}
	// Second: a normalized-equivalent URL, now failing.
	if _, err := svc.RecordCheckResult(ctx, "http://example.com/api", StatusFailed, nil, ptrParse()); err != nil {
		t.Fatalf("second RecordCheckResult err = %v", err)
	}

	if len(store.rows) != 1 {
		t.Fatalf("store rows = %d, want 1 (same normalized URL must not duplicate)", len(store.rows))
	}

	row, err := store.FindByHash(ctx, Hash("http://example.com/api"))
	if err != nil {
		t.Fatalf("FindByHash err = %v", err)
	}
	// The latest write wins.
	if row.Status != StatusFailed || row.CheckError != "parse" {
		t.Errorf("row = %+v, want the latest Failed/parse outcome", row)
	}
	if row.URL != "http://example.com/api" {
		t.Errorf("URL = %q, want the most recently recorded spelling", row.URL)
	}
}

func TestTestConnectionSuccessAndFailureEachLandOneRow(t *testing.T) {
	svc, store := newService("2026-12-16 10:00:03")
	ctx := context.Background()

	// test-connection success lands one Ok row.
	if _, err := svc.RecordCheckResult(ctx, "http://ok.example.com/api", StatusOk, intp(7), nil); err != nil {
		t.Fatalf("ok RecordCheckResult err = %v", err)
	}
	// test-connection failure lands one Failed row.
	if _, err := svc.RecordCheckResult(ctx, "http://bad.example.com/api", StatusFailed, nil, ptrBlocked()); err != nil {
		t.Fatalf("failed RecordCheckResult err = %v", err)
	}

	if len(store.rows) != 2 {
		t.Fatalf("store rows = %d, want 2 (one per URL)", len(store.rows))
	}

	ok, err := store.FindByHash(ctx, Hash("http://ok.example.com/api"))
	if err != nil {
		t.Fatalf("ok FindByHash err = %v", err)
	}
	if ok.Status != StatusOk || ok.CheckLatencyMs == nil || *ok.CheckLatencyMs != 7 {
		t.Errorf("ok row = %+v, want Ok with latency 7", ok)
	}

	bad, err := store.FindByHash(ctx, Hash("http://bad.example.com/api"))
	if err != nil {
		t.Fatalf("bad FindByHash err = %v", err)
	}
	if bad.Status != StatusFailed || bad.CheckError != "blocked" || bad.CheckLatencyMs != nil {
		t.Errorf("bad row = %+v, want Failed/blocked with nil latency", bad)
	}
}

// --- status invariants (negative examples) ---

func TestRecordRejectsInvalidCombinations(t *testing.T) {
	svc, _ := newService("2026-12-16 10:00:04")
	ctx := context.Background()

	cases := []struct {
		name      string
		status    Status
		latencyMs *int
		errKind   *CheckError
	}{
		{"Unknown is never written", StatusUnknown, nil, nil},
		{"Ok without measured latency", StatusOk, nil, nil},
		{"Ok with an error kind", StatusOk, intp(5), ptrParse()},
		{"Failed without an error kind", StatusFailed, nil, nil},
		{"Failed with a non-word error kind", StatusFailed, nil, ptrRaw()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := svc.RecordCheckResult(ctx, "http://example.com/api", c.status, c.latencyMs, c.errKind)
			if err == nil {
				t.Fatalf("RecordCheckResult err = nil, want validation error")
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if Code(err) != CodeValidation {
				t.Fatalf("Code = %q, want %q", Code(err), CodeValidation)
			}
		})
	}
}

// --- dependency failure (fault injection) ---

// failingStore wraps a Store and returns err from Upsert, simulating a
// persistence failure (e.g. the DB is down). RecordCheckResult must propagate
// the failure, not silently report success.
type failingStore struct{ err error }

func (f failingStore) Upsert(context.Context, Row) (int64, error) { return 0, f.err }
func (f failingStore) FindByHash(context.Context, string) (*Row, error) {
	return nil, ErrNotFound
}

func TestRecordPropagatesStoreFailure(t *testing.T) {
	svc := New(failingStore{err: errors.New("db down")}, Options{Now: func() string { return "2026-12-16 10:00:07" }})
	ctx := context.Background()

	checkedAt, err := svc.RecordCheckResult(ctx, "http://example.com/api", StatusOk, intp(5), nil)
	if err == nil {
		t.Fatalf("RecordCheckResult err = nil, want store failure propagated")
	}
	if checkedAt != "" {
		t.Errorf("checkedAt = %q, want empty on failure", checkedAt)
	}
}

// --- CurrentResult ---

func TestCurrentResultNeverCheckedIsUnknown(t *testing.T) {
	svc, _ := newService("2026-12-16 10:00:05")
	ctx := context.Background()

	res, err := svc.CurrentResult(ctx, "http://never.example.com/api")
	if err != nil {
		t.Fatalf("CurrentResult err = %v, want nil", err)
	}
	if res.Status != StatusUnknown {
		t.Errorf("Status = %v, want Unknown", res.Status)
	}
	if res.CheckedAt != nil || res.LatencyMs != nil || res.Error != "" {
		t.Errorf("never-checked result = %+v, want all-empty", res)
	}
}

func TestCurrentResultAfterRecord(t *testing.T) {
	svc, _ := newService("2026-12-16 10:00:06")
	ctx := context.Background()

	if _, err := svc.RecordCheckResult(ctx, "http://example.com/api", StatusOk, intp(33), nil); err != nil {
		t.Fatalf("RecordCheckResult err = %v", err)
	}

	res, err := svc.CurrentResult(ctx, "http://example.com/api")
	if err != nil {
		t.Fatalf("CurrentResult err = %v, want nil", err)
	}
	if res.Status != StatusOk {
		t.Errorf("Status = %v, want Ok", res.Status)
	}
	if res.LatencyMs == nil || *res.LatencyMs != 33 {
		t.Errorf("LatencyMs = %v, want 33", res.LatencyMs)
	}
	if res.CheckedAt == nil || *res.CheckedAt != "2026-12-16 10:00:06" {
		t.Errorf("CheckedAt = %v, want injected now", res.CheckedAt)
	}
}

// --- test helpers ---

func ptrParse() *CheckError {
	k := Parse
	return &k
}

func ptrBlocked() *CheckError {
	k := Blocked
	return &k
}

func ptrRaw() *CheckError {
	k := CheckError("raw exception message with secret=abc")
	return &k
}

var _ Store = failingStore{} // compile-time: failingStore satisfies Store
