package responses

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Memory is an in-memory implementation of the persistence ports (ThreadStore /
// Quota / ActionStore / FeedbackStore) for tests and local dev. It is not
// shared across processes and must not be used to persist real data. It
// faithfully emulates the ownership and conditional-update semantics the real
// adapters must provide: not-your-own threads are indistinguishable from
// missing ones, a consumed client action cannot be claimed twice, and a member
// credit refund is idempotent.
type Memory struct {
	mu sync.Mutex

	threads      map[int64]*Thread
	messages     map[int64][]*memMessage
	actions      map[string]*ClientAction
	feedback     []*FeedbackRow
	ledgers      map[int64]*memLedger
	quotaUsed    map[int64]int
	quotaLimits  map[int64]int
	defaultQuota int

	nextThreadID   int64
	nextMsgID      int64
	nextActionID   int64
	nextFeedbackID int64
	nextLedgerID   int64

	now func() time.Time
}

// memMessage is one stored ai_thread_message row.
type memMessage struct {
	ID         int64
	ThreadID   int64
	ResponseID string
	Role       string
	Content    string
	Payload    map[string]any
	Context    Message
	CreatedAt  string
}

// memLedger is one charged member-credit entry.
type memLedger struct {
	UserID   int64
	Amount   int
	Refunded bool
}

// NewMemory returns an empty Memory with now = time.Now and a default member
// quota of 1 (so the thinking mode charges/refunds are observable out of the
// box; tests override per-user via SetQuota).
func NewMemory() *Memory {
	return &Memory{
		threads:        map[int64]*Thread{},
		messages:       map[int64][]*memMessage{},
		actions:        map[string]*ClientAction{},
		ledgers:        map[int64]*memLedger{},
		quotaUsed:      map[int64]int{},
		quotaLimits:    map[int64]int{},
		defaultQuota:   1,
		nextThreadID:   1,
		nextMsgID:      1,
		nextActionID:   1,
		nextFeedbackID: 1,
		nextLedgerID:   1,
		now:            time.Now,
	}
}

// SetNow overrides the store clock (test helper).
func (m *Memory) SetNow(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now == nil {
		now = time.Now
	}
	m.now = now
}

// SetQuota sets the daily credit limit for a user (test helper).
func (m *Memory) SetQuota(userID int64, limit int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.quotaLimits == nil {
		m.quotaLimits = map[int64]int{}
	}
	m.quotaLimits[userID] = limit
}

func (m *Memory) nowFn() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Memory) quotaLimitFor(userID int64) int {
	if m.quotaLimits != nil {
		if l, ok := m.quotaLimits[userID]; ok {
			return l
		}
	}
	return m.defaultQuota
}

// --- inspection helpers (tests) ---

// Thread returns the thread with the given uid (nil when absent).
func (m *Memory) Thread(uid string) *Thread {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.threads {
		if t.UID == uid {
			return m.copyThread(t)
		}
	}
	return nil
}

// Messages returns the messages of a thread (copy).
func (m *Memory) Messages(threadID int64) []memMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]memMessage, 0, len(m.messages[threadID]))
	for _, msg := range m.messages[threadID] {
		out = append(out, *msg)
	}
	return out
}

// MessageCount returns the number of messages stored for a thread.
func (m *Memory) MessageCount(threadID int64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.messages[threadID])
}

// ThreadCount returns the number of threads stored.
func (m *Memory) ThreadCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.threads)
}

// Action returns the action with the given action_id (copy).
func (m *Memory) Action(actionID string) *ClientAction {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.actions[actionID]
	if !ok {
		return nil
	}
	cp := *a
	return &cp
}

// FeedbackRows returns all stored feedback rows (copy).
func (m *Memory) FeedbackRows() []FeedbackRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]FeedbackRow, 0, len(m.feedback))
	for _, f := range m.feedback {
		out = append(out, *f)
	}
	return out
}

// UsedQuota returns the charged credit usage of a user.
func (m *Memory) UsedQuota(userID int64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quotaUsed[userID]
}

// LedgerRefunded reports whether a ledger entry was refunded.
func (m *Memory) LedgerRefunded(ledgerID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.ledgers[ledgerID]
	return ok && l.Refunded
}

func (m *Memory) copyThread(t *Thread) *Thread {
	cp := *t
	return &cp
}

func (m *Memory) ownedLocked(owner ThreadOwner, t *Thread) bool {
	if owner.IsMember() {
		return t.UserID == owner.UserID
	}
	return t.UserID == 0 && t.ClientID == owner.ClientID
}

func (m *Memory) findOwnedLocked(owner ThreadOwner, uid string) *Thread {
	if owner.IsAnonymous() {
		return nil
	}
	for _, t := range m.threads {
		if t.UID == uid && m.ownedLocked(owner, t) {
			return t
		}
	}
	return nil
}

// --- ThreadStore ---

// ResolveForTurn implements ThreadStore.
func (m *Memory) ResolveForTurn(_ context.Context, owner ThreadOwner, threadUID, previousResponseID, input, searchMode string) (*Thread, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if threadUID != "" {
		t := m.findOwnedLocked(owner, threadUID)
		if t == nil {
			return nil, false, ErrNotFound
		}
		if t.MessageCount+2 > MaxMessages {
			return nil, false, ErrThreadMessageLimit
		}
		return m.copyThread(t), false, nil
	}

	if previousResponseID != "" {
		for tid, msgs := range m.messages {
			for _, msg := range msgs {
				if msg.ResponseID == previousResponseID {
					t := m.threads[tid]
					if t == nil || !m.ownedLocked(owner, t) {
						return nil, false, ErrNotFound
					}
					if t.MessageCount+2 > MaxMessages {
						return nil, false, ErrThreadMessageLimit
					}
					return m.copyThread(t), false, nil
				}
			}
		}
		return nil, false, ErrNotFound
	}

	// New session.
	id := m.nextThreadID
	m.nextThreadID++
	now := m.nowFn().Format(DateTimeLayout)
	t := &Thread{
		ID:         id,
		UID:        "thr_" + randomHex(12),
		UserID:     owner.UserID,
		ClientID:   owner.ClientID,
		Title:      truncateRunes(strings.TrimSpace(input), 40),
		SearchMode: searchMode,
		Status:     1,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	m.threads[id] = t
	return m.copyThread(t), true, nil
}

// DiscardIfEmpty implements ThreadStore.
func (m *Memory) DiscardIfEmpty(_ context.Context, threadID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.threads[threadID]
	if t != nil && t.MessageCount == 0 {
		delete(m.threads, threadID)
		delete(m.messages, threadID)
	}
	return nil
}

// AppendTurn implements ThreadStore.
func (m *Memory) AppendTurn(_ context.Context, threadID int64, responseID, input, answer string, payload map[string]any, searchMode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.threads[threadID]
	if t == nil {
		return ErrNotFound
	}
	now := m.nowFn().Format(DateTimeLayout)
	user := &memMessage{ID: m.nextMsgID, ThreadID: threadID, ResponseID: responseID, Role: "user", Content: input, Context: Message{Role: "user", Content: input}, CreatedAt: now}
	m.nextMsgID++
	assistant := &memMessage{ID: m.nextMsgID, ThreadID: threadID, ResponseID: responseID, Role: "assistant", Content: answer, Payload: payload, Context: Message{Role: "assistant", Content: answer}, CreatedAt: now}
	m.nextMsgID++
	m.messages[threadID] = append(m.messages[threadID], user, assistant)
	t.MessageCount += 2
	t.LastResponseID = responseID
	t.SearchMode = searchMode
	t.UpdatedAt = now
	return nil
}

// AppendAssistant implements ThreadStore.
func (m *Memory) AppendAssistant(_ context.Context, threadID int64, responseID, answer string, payload map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.threads[threadID]
	if t == nil {
		return ErrNotFound
	}
	now := m.nowFn().Format(DateTimeLayout)
	assistant := &memMessage{ID: m.nextMsgID, ThreadID: threadID, ResponseID: responseID, Role: "assistant", Content: answer, Payload: payload, Context: Message{Role: "assistant", Content: answer}, CreatedAt: now}
	m.nextMsgID++
	m.messages[threadID] = append(m.messages[threadID], assistant)
	t.MessageCount++
	t.LastResponseID = responseID
	t.UpdatedAt = now
	return nil
}

// Context implements ThreadStore (recent turns, ascending).
func (m *Memory) Context(_ context.Context, threadID int64) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msgs := m.messages[threadID]
	start := len(msgs) - 12
	if start < 0 {
		start = 0
	}
	var out []Message
	for i := len(msgs) - 1; i >= start; i-- {
		c := msgs[i].Context
		if c.Role == "user" || c.Role == "assistant" {
			out = append(out, Message{Role: c.Role, Content: c.Content})
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// OwnedByID implements ThreadStore.
func (m *Memory) OwnedByID(_ context.Context, owner ThreadOwner, threadID int64) (*Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner.IsAnonymous() || threadID <= 0 {
		return nil, nil
	}
	t := m.threads[threadID]
	if t == nil || !m.ownedLocked(owner, t) {
		return nil, nil
	}
	return m.copyThread(t), nil
}

// ThreadIDByResponseID implements ThreadStore.
func (m *Memory) ThreadIDByResponseID(_ context.Context, responseID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for tid, msgs := range m.messages {
		for _, msg := range msgs {
			if msg.ResponseID == responseID && msg.Role == "assistant" {
				return tid, nil
			}
		}
	}
	return 0, nil
}

// --- Quota ---

// AssertCanSpend implements Quota (guests never spend).
func (m *Memory) AssertCanSpend(_ context.Context, userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if userID <= 0 {
		return nil
	}
	if m.quotaUsed[userID] >= m.quotaLimitFor(userID) {
		return ErrMemberQuotaExceeded
	}
	return nil
}

// Charge implements Quota.
func (m *Memory) Charge(_ context.Context, userID int64, _ string, amount int, _, _ string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if userID <= 0 {
		return 0, nil
	}
	if m.quotaUsed[userID]+amount > m.quotaLimitFor(userID) {
		return 0, ErrMemberQuotaExceeded
	}
	m.quotaUsed[userID] += amount
	id := m.nextLedgerID
	m.nextLedgerID++
	m.ledgers[id] = &memLedger{UserID: userID, Amount: amount}
	return id, nil
}

// Refund implements Quota (idempotent: a second refund is a no-op).
func (m *Memory) Refund(_ context.Context, ledgerID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.ledgers[ledgerID]
	if !ok || l.Refunded {
		return nil
	}
	l.Refunded = true
	m.quotaUsed[l.UserID] -= l.Amount
	return nil
}

// --- ActionStore ---

// Find implements ActionStore.
func (m *Memory) Find(_ context.Context, actionID, responseID string) (*ClientAction, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.actions[actionID]
	if !ok || a.ResponseID != responseID {
		return nil, false, nil
	}
	cp := *a
	return &cp, true, nil
}

// Consume implements ActionStore (pending→consumed conditional claim).
func (m *Memory) Consume(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.actions {
		if a.ID == id {
			if a.Status != 1 {
				return false, nil
			}
			a.Status = 2
			a.ConsumedAt = m.nowFn().Format(DateTimeLayout)
			return true, nil
		}
	}
	return false, nil
}

// Create implements ActionStore.
func (m *Memory) Create(_ context.Context, in ClientActionInput) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextActionID
	m.nextActionID++
	actionID := "act_" + randomHex(12)
	m.actions[actionID] = &ClientAction{
		ID: id, ActionID: actionID, ThreadID: in.ThreadID, ResponseID: in.ResponseID,
		Name: in.Name, Arguments: in.Arguments, Status: 1, StateJSON: in.StateJSON,
		CreatedAt: in.CreatedAt,
	}
	return actionID, nil
}

// Release implements ActionStore (consumed→pending, idempotent).
func (m *Memory) Release(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.actions {
		if a.ID == id && a.Status == 2 {
			a.Status = 1
			a.ConsumedAt = ""
		}
	}
	return nil
}

// --- FeedbackStore ---

// FindFeedbackID implements FeedbackStore.
func (m *Memory) FindFeedbackID(_ context.Context, responseID, kind string, owner ThreadOwner) (int64, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.feedback {
		if f.ResponseID == responseID && f.Kind == kind && f.UserID == owner.UserID && f.ClientID == owner.ClientID {
			return f.ID, f.CreatedAt, true, nil
		}
	}
	return 0, "", false, nil
}

// Insert implements FeedbackStore.
func (m *Memory) Insert(_ context.Context, in FeedbackInput) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextFeedbackID
	m.nextFeedbackID++
	m.feedback = append(m.feedback, &FeedbackRow{
		ID: id, ResponseID: in.ResponseID, ThreadID: in.ThreadID, UserID: in.UserID, ClientID: in.ClientID,
		Kind: in.Kind, Rating: in.Rating, Reason: in.Reason, Detail: in.Detail,
		CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt,
	})
	return id, nil
}

// Update implements FeedbackStore.
func (m *Memory) Update(_ context.Context, id int64, rating, reason string, detail map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.feedback {
		if f.ID == id {
			f.Rating = rating
			f.Reason = reason
			f.Detail = detail
			f.UpdatedAt = m.nowFn().Format(DateTimeLayout)
		}
	}
	return nil
}

// CountBugReports implements FeedbackStore.
func (m *Memory) CountBugReports(_ context.Context, responseID string, owner ThreadOwner) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, f := range m.feedback {
		if f.ResponseID == responseID && f.Kind == KindBugReport && f.UserID == owner.UserID && f.ClientID == owner.ClientID {
			n++
		}
	}
	return n, nil
}

// --- nil-collaborator fallbacks (fail-closed) ---

var errNotWired = errors.New("responses: collaborator not wired")

type unavailableThreads struct{}

func (unavailableThreads) ResolveForTurn(context.Context, ThreadOwner, string, string, string, string) (*Thread, bool, error) {
	return nil, false, errNotWired
}
func (unavailableThreads) DiscardIfEmpty(context.Context, int64) error { return errNotWired }
func (unavailableThreads) AppendTurn(context.Context, int64, string, string, string, map[string]any, string) error {
	return errNotWired
}
func (unavailableThreads) AppendAssistant(context.Context, int64, string, string, map[string]any) error {
	return errNotWired
}
func (unavailableThreads) Context(context.Context, int64) ([]Message, error) { return nil, errNotWired }
func (unavailableThreads) OwnedByID(context.Context, ThreadOwner, int64) (*Thread, error) {
	return nil, errNotWired
}
func (unavailableThreads) ThreadIDByResponseID(context.Context, string) (int64, error) {
	return 0, errNotWired
}

type unavailableQuota struct{}

func (unavailableQuota) AssertCanSpend(context.Context, int64) error { return errNotWired }
func (unavailableQuota) Charge(context.Context, int64, string, int, string, string) (int64, error) {
	return 0, errNotWired
}
func (unavailableQuota) Refund(context.Context, int64) error { return errNotWired }

type unavailableRecaller struct{}

func (unavailableRecaller) Recall(context.Context, string, []string, int, int, CatalogFilter, bool) (RecallResult, error) {
	return RecallResult{}, errNotWired
}

type unavailableExpander struct{}

func (unavailableExpander) ExpandTerms(context.Context, string, string) ([]string, error) {
	return nil, errNotWired
}

type unavailableReranker struct{}

func (unavailableReranker) Rerank(context.Context, string, []Card, func(Card) string) ([]Card, error) {
	return nil, errNotWired
}

type unavailableFederation struct{}

func (unavailableFederation) SearchAndStore(context.Context, string, string, int) ([]ExternalItem, error) {
	return nil, errNotWired
}

type unavailableImage struct{}

func (unavailableImage) Enabled() bool  { return false }
func (unavailableImage) PromptMax() int { return 500 }
func (unavailableImage) Create(context.Context, int64, string, string) (ImageTask, error) {
	return ImageTask{}, errNotWired
}
func (unavailableImage) Statuses(context.Context, int64, []int64) ([]ImageTask, error) {
	return nil, errNotWired
}

type unavailableDriver struct{}

func (unavailableDriver) Stream(context.Context, DriverRequest, func(DriverEvent) error) (DriverResult, error) {
	return DriverResult{}, errNotWired
}

type unavailableActions struct{}

func (unavailableActions) Find(context.Context, string, string) (*ClientAction, bool, error) {
	return nil, false, errNotWired
}
func (unavailableActions) Consume(context.Context, int64) (bool, error) { return false, errNotWired }
func (unavailableActions) Create(context.Context, ClientActionInput) (string, error) {
	return "", errNotWired
}
func (unavailableActions) Release(context.Context, int64) error { return errNotWired }

type unavailableFeedback struct{}

func (unavailableFeedback) FindFeedbackID(context.Context, string, string, ThreadOwner) (int64, string, bool, error) {
	return 0, "", false, errNotWired
}
func (unavailableFeedback) Insert(context.Context, FeedbackInput) (int64, error) {
	return 0, errNotWired
}
func (unavailableFeedback) Update(context.Context, int64, string, string, map[string]any) error {
	return errNotWired
}
func (unavailableFeedback) CountBugReports(context.Context, string, ThreadOwner) (int, error) {
	return 0, errNotWired
}

type unavailableVariants struct{}

func (unavailableVariants) ValidateTarget(context.Context, *int64, *int64, *int64) (*PlaybackTarget, error) {
	return nil, errNotWired
}
func (unavailableVariants) SameNameVariants(context.Context, int64) ([]Variant, error) {
	return nil, errNotWired
}
func (unavailableVariants) VariantsNamed(context.Context, string) ([]Variant, error) {
	return nil, errNotWired
}

type noopLimiter struct{}

func (noopLimiter) RecordLlmCall(bool) {}
