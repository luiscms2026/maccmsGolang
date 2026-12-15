package milestone

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
)

// memoryStore is a synthetic Store over in-memory maps, with knobs for fault
// injection (recordErr, skipClaimedAfterRace).
type memoryStore struct {
	milestones map[int64]*Milestone
	claims     map[[2]int64]*ClaimRecord

	recordErr error
	// milestoneErr / claimedErr inject read failures. claimedErrOnCall selects
	// which Claimed call fails (0 = every call); claimedCalls counts Claimed
	// invocations so a race re-read (the 2nd call) can be made to fail alone.
	milestoneErr     error
	claimedErr       error
	claimedErrOnCall int
	claimedCalls     int
	// recorded captures the ledger grant side of RecordClaim so tests can assert
	// the idempotency key and biz type wiring the caller must supply.
	recorded []recordedClaim
}

type recordedClaim struct {
	userID      int64
	milestoneID int64
	balance     int64
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		milestones: map[int64]*Milestone{},
		claims:     map[[2]int64]*ClaimRecord{},
	}
}

func (s *memoryStore) Milestone(_ context.Context, id int64) (*Milestone, bool, error) {
	if s.milestoneErr != nil {
		return nil, false, s.milestoneErr
	}
	m, ok := s.milestones[id]
	if !ok {
		return nil, false, nil
	}
	return m, true, nil
}

func (s *memoryStore) Claimed(_ context.Context, userID, milestoneID int64) (*ClaimRecord, bool, error) {
	s.claimedCalls++
	if s.claimedErr != nil && (s.claimedErrOnCall == 0 || s.claimedErrOnCall == s.claimedCalls) {
		return nil, false, s.claimedErr
	}
	r, ok := s.claims[[2]int64{userID, milestoneID}]
	if !ok {
		return nil, false, nil
	}
	return r, true, nil
}

func (s *memoryStore) RecordClaim(_ context.Context, userID int64, m *Milestone) (int64, error) {
	if s.recordErr != nil {
		return 0, s.recordErr
	}
	key := [2]int64{userID, m.ID}
	if _, exists := s.claims[key]; exists {
		return 0, ErrAlreadyClaimed
	}
	s.claims[key] = &ClaimRecord{Days: m.Days, Points: m.Points}
	balance := int64(0)
	for _, r := range s.claims {
		balance += r.Points
	}
	s.recorded = append(s.recorded, recordedClaim{userID: userID, milestoneID: m.ID, balance: balance})
	return balance, nil
}

func TestIdempotencyKey(t *testing.T) {
	if got := IdempotencyKey(42); got != "milestone:42" {
		t.Fatalf("IdempotencyKey(42) = %q, want %q", got, "milestone:42")
	}
	if got := IdempotencyKey(0); got != "milestone:0" {
		t.Fatalf("IdempotencyKey(0) = %q, want %q", got, "milestone:0")
	}
}

func TestClaimFresh(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}

	svc := NewService(st)
	got, err := svc.Claim(ctx, 1, 7, 9)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if got.AlreadyClaimed {
		t.Fatalf("Claim() AlreadyClaimed = true, want false")
	}
	if got.MilestoneID != 7 || got.Points != 100 {
		t.Fatalf("Claim() = %+v, want milestone 7 / points 100", got)
	}
	if got.BalanceAfter != 100 {
		t.Fatalf("Claim() BalanceAfter = %d, want 100", got.BalanceAfter)
	}
	if len(st.recorded) != 1 {
		t.Fatalf("RecordClaim calls = %d, want 1", len(st.recorded))
	}
	if r := st.recorded[0]; r.milestoneID != 7 || r.userID != 1 {
		t.Fatalf("RecordClaim got %+v, want user 1 / milestone 7", r)
	}
}

func TestClaimBoundaryEqualDays(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[3] = &Milestone{ID: 3, Name: "连签 3 天", Days: 3, Points: 30, Status: StatusEnabled}

	got, err := NewService(st).Claim(ctx, 1, 3, 3) // serialDays == days is eligible
	if err != nil {
		t.Fatalf("Claim(serialDays==days) error = %v, want nil", err)
	}
	if got.AlreadyClaimed {
		t.Fatalf("Claim(serialDays==days) AlreadyClaimed = true, want false")
	}
}

func TestClaimNotEligible(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}

	_, err := NewService(st).Claim(ctx, 1, 7, 6)
	if NotEligibleCode(err) != CodeNotEligible {
		t.Fatalf("Claim() error = %v, want NotEligibleError", err)
	}
	var ne *NotEligibleError
	if !errors.As(err, &ne) {
		t.Fatalf("Claim() error type = %T, want *NotEligibleError", err)
	}
	if ne.SerialDays != 6 || ne.Required != 7 {
		t.Fatalf("NotEligibleError = %+v, want serial 6 / required 7", ne)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no side effect)", len(st.recorded))
	}
}

func TestClaimNotFound(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()

	_, err := NewService(st).Claim(ctx, 1, 99, 30)
	if NotFoundCode(err) != CodeNotFound {
		t.Fatalf("Claim() error = %v, want NotFoundError", err)
	}
}

func TestClaimDisabledMilestone(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusDisabled}

	_, err := NewService(st).Claim(ctx, 1, 7, 30)
	if NotFoundCode(err) != CodeNotFound {
		t.Fatalf("Claim(disabled) error = %v, want NotFoundError", err)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}

func TestClaimAlreadyClaimed(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	st.claims[[2]int64{1, 7}] = &ClaimRecord{Days: 7, Points: 100}

	got, err := NewService(st).Claim(ctx, 1, 7, 30)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if !got.AlreadyClaimed {
		t.Fatalf("Claim() AlreadyClaimed = false, want true")
	}
	if got.Points != 100 {
		t.Fatalf("Claim() Points = %d, want 100 (original grant)", got.Points)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no re-grant)", len(st.recorded))
	}
}

// TestClaimOrderingAlreadyClaimedBrokenStreak pins v10's decision order: the
// eligibility check runs before the claimed check, so a member who claimed and
// then broke their streak gets not_eligible — not already_claimed.
func TestClaimOrderingAlreadyClaimedBrokenStreak(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	st.claims[[2]int64{1, 7}] = &ClaimRecord{Days: 7, Points: 100}

	_, err := NewService(st).Claim(ctx, 1, 7, 3) // claimed before, streak now 3 < 7
	if NotEligibleCode(err) != CodeNotEligible {
		t.Fatalf("Claim() error = %v, want NotEligibleError (not already_claimed)", err)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}

// TestClaimConcurrentDuplicate injects a primary-key conflict on RecordClaim and
// verifies the service re-reads the winner's row and returns already_claimed
// without a second grant.
func TestClaimConcurrentDuplicate(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	// The winner wrote 100 points before our transaction committed; our insert
	// then collides on (user_id, milestone_id).
	st.recordErr = ErrAlreadyClaimed
	st.claims[[2]int64{1, 7}] = &ClaimRecord{Days: 7, Points: 100}

	got, err := NewService(st).Claim(ctx, 1, 7, 9)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if !got.AlreadyClaimed {
		t.Fatalf("Claim() AlreadyClaimed = false, want true")
	}
	if got.Points != 100 {
		t.Fatalf("Claim() Points = %d, want 100 (winner's grant)", got.Points)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0 (no re-grant)", len(st.recorded))
	}
}

func TestClaimStoreErrorPropagates(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}

	sentinel := errors.New("db down")
	st.recordErr = sentinel
	_, err := NewService(st).Claim(ctx, 1, 7, 9)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Claim() error = %v, want sentinel", err)
	}
}

// TestClaimComposesWithSign pins the wiring: serialDays is computed by the sign
// package's CurrentSerialDays (T18) and fed to Claim, so this slice never
// re-models the date arithmetic.
func TestClaimComposesWithSign(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[3] = &Milestone{ID: 3, Name: "连签 3 天", Days: 3, Points: 30, Status: StatusEnabled}

	// A streak ending yesterday: 12-15..12-17 signed, serial_days stored 3 on
	// the 17th, today 12-18 not signed yet → CurrentSerialDays falls back to 3.
	today := "2026-12-18"
	lookup := func(date string) (int, bool) {
		if date == "2026-12-17" {
			return 3, true
		}
		return 0, false
	}
	serialDays, err := sign.CurrentSerialDays(today, lookup)
	if err != nil {
		t.Fatalf("CurrentSerialDays error = %v, want nil", err)
	}
	if serialDays != 3 {
		t.Fatalf("CurrentSerialDays = %d, want 3", serialDays)
	}

	got, err := NewService(st).Claim(ctx, 1, 3, serialDays)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if got.AlreadyClaimed {
		t.Fatalf("Claim() AlreadyClaimed = true, want false")
	}
	if got.Points != 30 {
		t.Fatalf("Claim() Points = %d, want 30", got.Points)
	}
}

// TestClaimMilestoneReadErrorPropagates pins that a failed milestone read is
// surfaced to the caller, with no claim-log or ledger side effect.
func TestClaimMilestoneReadErrorPropagates(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	sentinel := errors.New("milestone read down")
	st.milestoneErr = sentinel

	_, err := NewService(st).Claim(ctx, 1, 7, 9)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Claim() error = %v, want sentinel", err)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}

// TestClaimClaimedReadErrorPropagates pins that a failed claim-log read is
// surfaced to the caller, with no claim-log or ledger side effect.
func TestClaimClaimedReadErrorPropagates(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	sentinel := errors.New("claim log read down")
	st.claimedErr = sentinel

	_, err := NewService(st).Claim(ctx, 1, 7, 9)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Claim() error = %v, want sentinel", err)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}

// TestClaimConcurrentDuplicateRacedMissing pins v11's `$raced !== null ? … : $points`
// fallback: after a concurrent duplicate, if the winner's row is no longer
// readable, the claim still returns already_claimed=true with the milestone's
// configured points and never grants again.
func TestClaimConcurrentDuplicateRacedMissing(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	st.recordErr = ErrAlreadyClaimed
	// No claim row: the re-read after the duplicate finds nothing.

	got, err := NewService(st).Claim(ctx, 1, 7, 9)
	if err != nil {
		t.Fatalf("Claim() error = %v, want nil", err)
	}
	if !got.AlreadyClaimed {
		t.Fatalf("Claim() AlreadyClaimed = false, want true")
	}
	if got.Points != 100 {
		t.Fatalf("Claim() Points = %d, want 100 (configured fallback)", got.Points)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}

// TestClaimConcurrentDuplicateReReadErrorPropagates pins that a failed re-read
// after a concurrent duplicate surfaces the store error — the service does not
// swallow it into a phantom grant.
func TestClaimConcurrentDuplicateReReadErrorPropagates(t *testing.T) {
	ctx := context.Background()
	st := newMemoryStore()
	st.milestones[7] = &Milestone{ID: 7, Name: "连签 7 天", Days: 7, Points: 100, Status: StatusEnabled}
	st.recordErr = ErrAlreadyClaimed
	sentinel := errors.New("re-read down")
	st.claimedErr = sentinel
	st.claimedErrOnCall = 2 // only the post-race re-read fails

	_, err := NewService(st).Claim(ctx, 1, 7, 9)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Claim() error = %v, want sentinel", err)
	}
	if len(st.recorded) != 0 {
		t.Fatalf("RecordClaim calls = %d, want 0", len(st.recorded))
	}
}
